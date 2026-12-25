package desk

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"code-review-agent/internal/llm"
)

type pendingTurn struct {
	Calls      []llm.FunctionCall `json:"calls"`
	ResponseID string             `json:"response_id,omitempty"`
	Thinking   string             `json:"reasoning_content,omitempty"`
	Content    string             `json:"content,omitempty"`
	Trace      int64              `json:"trace"`
	ForumIDs   []int64            `json:"forum_ids,omitempty"`
	Final      bool               `json:"final"`
	Rebase     bool               `json:"rebase,omitempty"`
	UseID      bool               `json:"-"`
}

func (a *App) stageSession(run *reviewRun, i int) error {
	s := run.sessions[i]
	run.live.mu.Lock()
	run.live.doc.Boundaries[i] = boundary{Logged: s.logged, Round: s.round, History: s.history, NextTrim: s.nextTrim, Observed: s.observed, Retired: s.retired, Focus: s.focus, Pending: s.pending, MailSeen: s.mailSeen, WaitChildren: s.waitChildren && s.pending == nil, GuardianTopic: s.guardianTopic, GuardianPost: s.guardianPost}
	run.live.mu.Unlock()
	return a.saveSessionLocked(run, "running")
}
func (a *App) resumePending(run *reviewRun, i, part int, final bool) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := a.runs[run.clientID]
	if active == nil || active.live != run.live {
		return false, errStale
	}
	if run.sessions[i].pending.Final != final {
		return false, invalid("断点阶段不一致")
	}
	done, err := a.executePending(run, i, part)
	if err == nil {
		err = a.commitTurn(run, i, done)
	}
	return done, err
}

// Children always retire after submit_review. A primary retires only in finite
// mode; infinite mode keeps the task alive until budget or manual stop.
func (r *reviewRun) endsPart(i int, submitted bool) bool {
	if i != 0 {
		return submitted
	}
	return submitted && !r.infinite
}

// a.mu is held; liveBatch temporarily releases it only around remote I/O.
func (a *App) executePending(run *reviewRun, i, part int) (bool, error) {
	session := &run.sessions[i]
	p := session.pending
	if p == nil {
		return false, invalid("缺少待执行批次")
	}
	plan := run.plan(i, p.Final)
	delivery := forumDelivery{ids: p.ForumIDs, leaving: i != 0, canContinue: true}
	if _, err := a.db.Exec(`UPDATE agent_turns SET state='executing' WHERE id=?`, p.Trace); err != nil {
		return false, err
	}
	history, done, err := a.liveBatch(run, i, memberName(i), session.history, p.Calls, p.Final, plan, delivery)
	if err != nil {
		return false, err
	}
	done = done && run.endsPart(i, done)
	session.history = history
	run.addChildren(plan, part)
	if i == 0 && session.waitChildren {
		if _, err = a.db.Exec(`UPDATE members SET state='waiting' WHERE task_id=? AND name=?`, run.task, memberName(0)); err != nil {
			return false, err
		}
	}
	if run.chat {
		first := len(history) - 2*len(p.Calls)
		history[first].Reasoning = p.Thinking
		history[first].Content = p.Content
	}
	if len(session.mailSeen) > 0 {
		if _, err = a.db.Exec(`UPDATE agent_messages SET state='delivered' WHERE task_id=? AND member=? AND state='pending' AND id IN (SELECT value FROM json_each(?))`, run.task, i, encode(session.mailSeen)); err != nil {
			return false, err
		}
	}
	if _, err = a.db.Exec(`UPDATE agent_turns SET state='completed' WHERE id=?`, p.Trace); err != nil {
		return false, err
	}
	session.pending = nil
	session.observed = 0
	if !done && run.continuation && !session.disabled && p.UseID && !p.Rebase {
		session.previousID = p.ResponseID
		session.deltaAt = len(history) - len(p.Calls)
		if session.previousID == "" {
			session.disabled = true
		}
	}
	return done, nil
}
func (a *App) pendingCallsMatch(tid int64, doc sessionDoc, calls int64) bool {
	if calls < doc.Calls {
		return false
	}
	pending := map[string]bool{}
	for i, b := range doc.Boundaries {
		if b.Pending != nil {
			for _, c := range b.Pending.Calls {
				pending[fmt.Sprintf("%d/%s/%s", b.Pending.Trace, memberName(i), c.CallID)] = true
			}
		}
	}
	rows, err := query(a.db, `SELECT trace_id,author,call_id FROM calls WHERE task_id=? ORDER BY id LIMIT -1 OFFSET ?`, tid, doc.Calls)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if !pending[fmt.Sprintf("%d/%s/%s", r["trace_id"], r["author"], r["call_id"])] {
			return false
		}
	}
	return true
}
func callResult(tx interface{ QueryRow(string, ...any) *sql.Row }, task, trace int64, name string, c llm.FunctionCall) (string, bool, error) {
	var tool, args, result string
	var done bool
	err := tx.QueryRow(`SELECT tool,arguments,result,finished FROM calls WHERE task_id=? AND trace_id=? AND author=? AND call_id=? ORDER BY id DESC LIMIT 1`, task, trace, name, c.CallID).Scan(&tool, &args, &result, &done)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if tool != c.Name || args != c.Arguments {
		return "", false, invalid("工具断点与待执行参数不一致")
	}
	if result == "" {
		return "", false, invalid("旧工具记录缺少结果，无法安全重放")
	}
	return result, done, nil
}
func completedResult(c llm.FunctionCall, result string) bool {
	if c.Name != "submit_review" {
		return false
	}
	var v map[string]any
	if json.Unmarshal([]byte(result), &v) != nil {
		return false
	}
	return v["ok"] == true && v["submitted"] != false
}
