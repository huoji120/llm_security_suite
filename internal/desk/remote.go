package desk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

type remoteWork struct {
	command    wire.RemoteCommand
	sent       bool
	dispatched chan struct{}
	done       chan struct{}
	output     json.RawMessage
}
type remoteQueue struct {
	mu      sync.Mutex
	pending map[string]*remoteWork
	order   []string
}

func (q *remoteQueue) poll(result *wire.RemoteResult) (*wire.RemoteCommand, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if result != nil {
		if len(result.Output) > 1800<<10 || !json.Valid(result.Output) {
			return nil, errStale
		}
		if w := q.pending[result.ID]; w != nil && w.sent && w.output == nil {
			w.output = result.Output
			close(w.done)
		}
	}
	active := 0
	for _, w := range q.pending {
		if w.sent && w.output == nil {
			active++
		}
	}
	if active >= 2 {
		return nil, nil
	}
	for _, id := range q.order {
		if w := q.pending[id]; w != nil && !w.sent {
			w.sent = true
			close(w.dispatched)
			return &w.command, nil
		}
	}
	return nil, nil
}
func (q *remoteQueue) execute(ctx context.Context, tool string, args json.RawMessage) (string, error) {
	w := &remoteWork{command: wire.RemoteCommand{ID: token(), Tool: tool, Arguments: args}, done: make(chan struct{}), dispatched: make(chan struct{})}
	q.mu.Lock()
	q.pending[w.command.ID] = w
	q.order = append(q.order, w.command.ID)
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		delete(q.pending, w.command.ID)
		for i, id := range q.order {
			if id == w.command.ID {
				q.order = append(q.order[:i], q.order[i+1:]...)
				break
			}
		}
	}()
	select {
	case <-ctx.Done():
		return "", context.Cause(ctx)
	case <-w.dispatched:
	}
	timer := time.NewTimer(150 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", context.Cause(ctx)
	case <-timer.C:
		return "", invalid("客户端工具结果超时，未自动重放")
	case <-w.done:
		return string(w.output), nil
	}
}
func (a *App) remoteCall(run *reviewRun, author string, call llm.FunctionCall) (string, error) {
	if run.remote == nil {
		return "", invalid("请更新客户端以支持远程工具")
	}
	tool, args := call.Name, json.RawMessage(call.Arguments)
	revision := 0
	original := digestBytes([]byte(tool + "\n" + string(args)))
	var priorDigest, priorStatus, priorResult string
	priorErr := a.db.QueryRow(`SELECT digest,status,result FROM remote_actions WHERE task_id=? AND author=? AND call_id=?`, run.task, author, call.CallID).Scan(&priorDigest, &priorStatus, &priorResult)
	if priorErr == nil {
		if priorDigest != original {
			return "", llm.ErrToolProtocol
		}
		if priorStatus == "done" {
			return priorResult, nil
		}
		return encode(row{"error": "之前的远程调用已发送但结果未知，不会自动重复执行，请先检查已有副作用"}), nil
	}
	if !errors.Is(priorErr, sql.ErrNoRows) {
		return "", priorErr
	}
	if tool == "use_python_tool" {
		tool = "python"
	}
	if tool == "python" {
		v, err := wire.DecodeTool("python", string(args))
		if err != nil {
			return "", err
		}
		py := v.(wire.PythonArgs)
		if py.ToolID > 0 {
			var stored pythonTool
			if err := a.db.QueryRow(`SELECT code,revision FROM python_tools WHERE id=?`, py.ToolID).Scan(&stored.Code, &revision); err != nil {
				return encode(row{"error": "工具不存在或已删除"}), nil
			}
			py.Code = stored.Code
			py.ToolID = 0
			args = json.RawMessage(encode(py))
		}
	}
	if _, err := a.db.Exec(`INSERT INTO remote_actions(task_id,author,call_id,digest,status) VALUES(?,?,?,?,'sent')`, run.task, author, call.CallID, original); err != nil {
		return "", err
	}
	result, err := run.remote.execute(run.ctx, tool, args)
	if err != nil {
		return "", err
	}
	if revision > 0 {
		var v row
		if json.Unmarshal([]byte(result), &v) == nil {
			v["tool_revision"] = revision
			result = encode(v)
		}
	}
	saved := result
	if len(saved) > wire.MaxToolOutput {
		saved = encode(row{"completed": true, "output_unavailable": true, "preview": clip(result, wire.MaxToolOutput), "note": "超长结果只在当前 Agent 内存缓冲中保存，已执行的操作不会自动重放"})
	}
	_, err = a.db.Exec(`UPDATE remote_actions SET status='done',result=? WHERE task_id=? AND author=? AND call_id=?`, saved, run.task, author, call.CallID)
	return result, err
}
