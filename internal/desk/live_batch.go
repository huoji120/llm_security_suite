package desk

import (
	"context"
	"encoding/json"

	"code-review-agent/internal/llm"
)

// Called with a.mu held. Model arguments are validated as a whole before any
// action. Remote calls release the manager lock while awaiting the client.
// Unlike purely local batches, external Python side effects cannot roll back.
func (a *App) liveBatch(run *reviewRun, index int, name string, history []llm.Message, calls []llm.FunctionCall, final bool, plan *spawnPlan, delivery forumDelivery) ([]llm.Message, bool, error) {
	parsed, ok := validateBatch(history, calls, index == 0, plan, run.guardian)
	if !ok {
		return history, false, llm.ErrToolProtocol
	}
	results := make([]string, len(calls))
	done := false
	spawned := 0
	var created []arguments
	session := &run.sessions[index]
	trace := int64(0)
	if session.pending != nil {
		trace = session.pending.Trace
	}
	ctx := context.WithValue(run.ctx, traceKey{}, trace)
	countCall := func() (bool, error) {
		if _, err := a.db.Exec(`UPDATE tasks SET calls_used=calls_used+1 WHERE id=? AND state='running'`, run.task); err != nil {
			return false, err
		}
		reached := run.meter.observeCall()
		if reached {
			run.cancel(errBudget)
		}
		return reached, nil
	}
	for i, c := range calls {
		if run.ctx.Err() != nil {
			return history, false, context.Cause(run.ctx)
		}
		cached, finished, err := callResult(a.db, run.task, trace, name, c)
		if err != nil {
			return history, false, err
		}
		if finished {
			results[i] = cached
			done = completedResult(c, cached)
			if c.Name == "wait" || requiresWait(c, cached) {
				session.waitChildren = true
			}
			if c.Name == "spawn_agent" {
				var v row
				_ = json.Unmarshal([]byte(cached), &v)
				if v["agent"] != nil {
					spawned++
					created = append(created, parsed[i])
				}
			}
			continue
		}
		switch {
		case c.Name == "read_buffer" || c.Name == "wait":
			if c.Name == "wait" {
				session.waitChildren = true
				results[i] = encode(row{"wait": true, "message": "子任务全部结束后自动继续。"})
			} else {
				results[i] = encode(session.readBuffer(parsed[i].Buffer))
			}
			_, err = a.db.Exec(`INSERT INTO calls(task_id,author,call_id,tool,arguments,result,trace_id,finished) VALUES(?,?,?,?,?,?,?,1)`, run.task, name, c.CallID, c.Name, c.Arguments, journalOutput(results[i]), trace)
			if reached, e := countCall(); e != nil {
				return history, false, e
			} else if reached {
				return history, false, context.Cause(run.ctx)
			}
		case c.Name == "request_approval":
			run.live.mu.Lock()
			run.live.event(index, "提交人工审批")
			run.live.mu.Unlock()
			a.mu.Unlock()
			output, e := a.awaitApproval(run, index, name, c, parsed[i].Approval)
			a.mu.Lock()
			active := a.runs[run.clientID]
			if active == nil || active.live != run.live || run.ctx.Err() != nil {
				return history, false, errStale
			}
			if e != nil {
				return history, false, e
			}
			results[i] = output
			_, err = a.db.Exec(`INSERT INTO calls(task_id,author,call_id,tool,arguments,result,trace_id,finished) VALUES(?,?,?,?,?,?,?,1)`, run.task, name, c.CallID, c.Name, c.Arguments, journalOutput(results[i]), trace)
			if reached, e := countCall(); e != nil {
				return history, false, e
			} else if reached {
				return history, false, context.Cause(run.ctx)
			}
		case c.Name == "read" || c.Name == "python" || c.Name == "use_python_tool" || c.Name == "git_inspect" || c.Name == "list_files" || c.Name == "search_content":
			run.live.mu.Lock()
			run.live.event(index, "客户端执行 "+c.Name)
			run.live.mu.Unlock()
			a.mu.Unlock()
			output, e := a.remoteCall(run, name, c)
			a.mu.Lock()
			active := a.runs[run.clientID]
			if active == nil || active.live != run.live || run.ctx.Err() != nil {
				return history, false, errStale
			}
			if e != nil {
				return history, false, e
			}
			results[i] = output
			_, err = a.db.Exec(`INSERT INTO calls(task_id,author,call_id,tool,arguments,result,trace_id,finished) VALUES(?,?,?,?,?,?,?,1)`, run.task, name, c.CallID, c.Name, c.Arguments, journalOutput(results[i]), trace)
			if reached, e := countCall(); e != nil {
				return history, false, e
			} else if reached {
				return history, false, context.Cause(run.ctx)
			}
		default:
			var p *spawnPlan
			if c.Name == "spawn_agent" {
				p = &spawnPlan{first: plan.first + spawned, remaining: plan.remaining - spawned, allowed: plan.allowed}
			}
			callCtx := ctx
			if c.Name == "submit_finding" {
				run.live.mu.Lock()
				run.live.event(index, "主模型审核漏洞")
				run.live.mu.Unlock()
				a.mu.Unlock()
				outcome := a.reviewFinding(run.ctx, run, run.task, name, parsed[i].Finding)
				a.mu.Lock()
				active := a.runs[run.clientID]
				if active == nil || active.live != run.live || run.ctx.Err() != nil {
					return history, false, errStale
				}
				callCtx = context.WithValue(ctx, findingReviewKey{}, map[string]findingReviewOutcome{c.CallID: outcome})
			}
			var h []llm.Message
			var finished bool
			h, finished, err = a.batch(callCtx, run.task, name, nil, []llm.FunctionCall{c}, final, p, delivery)
			if err == nil {
				results[i] = h[len(h)-1].Content
				done = finished
				if p != nil {
					spawned++
					created = append(created, p.children...)
				}
			} else if err != context.Canceled && run.ctx.Err() == nil {
				// Failed calls still have paired outputs. Never ask the model to replay
				// an earlier Python call merely because a later forum action failed.
				results[i] = encode(row{"error": publicError(err), "executed": false})
				_, err = a.db.Exec(`INSERT INTO calls(task_id,author,call_id,tool,arguments,result,trace_id,finished) VALUES(?,?,?,?,?,?,?,1)`, run.task, name, c.CallID, c.Name, c.Arguments, journalOutput(results[i]), trace)
				if reached, e := countCall(); e != nil {
					return history, false, e
				} else if reached {
					return history, false, context.Cause(run.ctx)
				}
			}
		}
		if run.ctx.Err() != nil {
			return history, false, context.Cause(run.ctx)
		}
		if err != nil {
			return history, false, err
		}
		if requiresWait(c, results[i]) {
			session.waitChildren = true
		}
		results[i] = session.bound(c.Name, results[i])
		if _, err = a.db.Exec(`UPDATE calls SET result=? WHERE task_id=? AND trace_id=? AND author=? AND call_id=?`, results[i], run.task, trace, name, c.CallID); err != nil {
			return history, false, err
		}
		if err = a.stageSession(run, index); err != nil {
			return history, false, err
		}
	}
	if plan != nil {
		plan.children = created
	}
	for _, c := range calls {
		history = append(history, llm.Message{Type: "function_call", ID: c.ID, CallID: c.CallID, Name: c.Name, Arguments: c.Arguments})
	}
	for i, c := range calls {
		history = append(history, llm.Message{Type: "function_call_output", CallID: c.CallID, Content: results[i]})
	}
	return history, done, nil
}

func requiresWait(c llm.FunctionCall, output string) bool {
	if c.Name != "submit_review" {
		return false
	}
	var result struct{ Wait bool }
	return json.Unmarshal([]byte(output), &result) == nil && result.Wait
}
