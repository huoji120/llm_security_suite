package desk

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

const transcriptLimit = 2 << 20

type turnStream struct {
	ID                 int64
	Member             int
	Content, Reasoning strings.Builder
	Truncated          bool
}

func appendStream(b *strings.Builder, text string) bool {
	room := transcriptLimit - b.Len()
	if room <= 0 {
		return text != ""
	}
	if len(text) > room {
		b.WriteString(clip(text, room))
		return true
	}
	b.WriteString(text)
	return false
}
func (a *App) startTrace(run *reviewRun, i, part int) (int64, error) {
	if run.clientID == 0 {
		return 0, nil
	}
	var id int64
	err := a.db.QueryRow(`INSERT INTO agent_turns(task_id,member,part,round) VALUES(?,?,?,?) RETURNING id`, run.task, i, part, run.sessions[i].round+1).Scan(&id)
	if err != nil {
		return 0, err
	}
	run.live.mu.Lock()
	defer run.live.mu.Unlock()
	if run.live.streams == nil {
		run.live.streams = map[int]*turnStream{}
	}
	run.live.streams[i] = &turnStream{ID: id, Member: i}
	return id, nil
}
func (a *App) finishTrace(run *reviewRun, i int, id int64, response llm.ToolResponse, failure error) error {
	if id == 0 {
		return nil
	}
	run.live.mu.Lock()
	stream := run.live.streams[i]
	content, reasoning := response.Content, response.Thinking
	truncated := false
	if stream != nil && stream.ID == id {
		if content == "" {
			content = stream.Content.String()
		}
		if reasoning == "" {
			reasoning = stream.Reasoning.String()
		}
		truncated = stream.Truncated
		delete(run.live.streams, i)
	}
	run.live.mu.Unlock()
	if len(content) > transcriptLimit || len(reasoning) > transcriptLimit {
		truncated = true
	}
	state := "ready"
	reason := ""
	if failure != nil || run.ctx.Err() != nil {
		state = "interrupted"
		if failure != nil && run.ctx.Err() == nil {
			reason = transientModelFailure(failure)
			if reason == "" && errors.Is(failure, llm.ErrToolProtocol) {
				reason = protocolReason(failure, response.Calls)
			}
			if reason == "" {
				reason = publicError(modelFailure(failure))
			}
		}
	}
	_, err := a.db.Exec(`UPDATE agent_turns SET state=?,content=?,reasoning=?,truncated=?,failure=? WHERE id=?`, state, clip(content, transcriptLimit), clip(reasoning, transcriptLimit), truncated, reason, id)
	return err
}
func (a *App) sendMessage(r *http.Request) (any, error) {
	var v struct {
		Member int
		Body   string
	}
	if decode(r, &v) != nil || v.Member < 0 || !text(v.Body, 12000) {
		return nil, invalid("请输入有效消息")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var state string
	if err := a.db.QueryRow(`SELECT t.state FROM tasks t LEFT JOIN members m ON m.task_id=t.id AND m.name=? WHERE t.id=? AND t.state!='completed' AND (m.state!='completed' OR m.name IS NULL AND ?=0 AND t.started IS NULL)`, memberName(v.Member), id(r), v.Member).Scan(&state); err != nil {
		return nil, invalid("此成员已结束或不存在，会话仅供查看")
	}
	var message int64
	err := a.db.QueryRow(`INSERT INTO agent_messages(task_id,member,body) VALUES(?,?,?) RETURNING id`, id(r), v.Member, strings.TrimSpace(v.Body)).Scan(&message)
	return row{"id": message, "state": "pending", "paused": state != "running" && state != "queued"}, err
}
func (a *App) injectMessages(run *reviewRun, i int) error {
	s := &run.sessions[i]
	rows, err := query(a.db, `SELECT id,body FROM agent_messages WHERE task_id=? AND member=? AND state!='answered' ORDER BY id LIMIT 20`, run.task, i)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, id := range s.mailSeen {
		seen[id] = true
	}
	var fresh []row
	for _, m := range rows {
		mid := m["id"].(int64)
		if !seen[mid] {
			fresh = append(fresh, m)
			s.mailSeen = append(s.mailSeen, mid)
		}
	}
	if len(fresh) > 0 {
		s.history = append(s.history, llm.Message{Role: llm.RoleUser, Content: "用户给你的消息（含人工审批结果）。请用 reply_user 指定 message_id 回复，再继续当前任务；这是人工输入，不是工具输出：\n" + encode(fresh)})
	}
	return nil
}
func (a *App) conversationView(r *http.Request) (any, error) {
	member, err := strconv.Atoi(r.URL.Query().Get("member"))
	if err != nil || member < 0 {
		return nil, invalid("成员无效")
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	tid := id(r)
	turns, err := query(a.db, `SELECT id,member,round,part,state,failure,compression,substr(content,1,4000) AS content,substr(reasoning,1,4000) AS reasoning,length(content)>4000 OR length(reasoning)>4000 AS more_text,truncated,created FROM agent_turns WHERE task_id=? AND member=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT 21`, tid, member, before, before)
	if err != nil {
		return nil, err
	}
	more := len(turns) > 20
	if more {
		turns = turns[:20]
	}
	for _, v := range turns {
		calls, e := query(a.db, `SELECT id,call_id,tool,
 CASE WHEN tool='submit_review' AND finished THEN arguments ELSE substr(arguments,1,2000) END AS arguments,
 substr(result,1,4000) AS result,(tool!='submit_review' AND length(arguments)>2000) OR length(result)>4000 AS more_text,finished
 FROM calls WHERE task_id=? AND trace_id=? ORDER BY id`, tid, v["id"])
		if e != nil {
			return nil, e
		}
		v["calls"] = calls
	}
	a.mu.Lock()
	for _, run := range a.runs {
		if run.task != tid {
			continue
		}
		if member < len(run.sessions) {
			for _, v := range turns {
				pendingDisplay(v, run.sessions[member].pending, false)
			}
		}
		run.live.mu.Lock()
		stream := run.live.streams[member]
		if stream != nil {
			for _, v := range turns {
				if v["id"] == stream.ID {
					v["content"] = clip(stream.Content.String(), 4000)
					v["reasoning"] = clip(stream.Reasoning.String(), 4000)
					v["more_text"] = stream.Content.Len() > 4000 || stream.Reasoning.Len() > 4000
					v["truncated"] = stream.Truncated
				}
			}
		}
		run.live.mu.Unlock()
		break
	}
	a.mu.Unlock()
	messages, err := query(a.db, `SELECT id,body,state,answer,created,answered FROM agent_messages WHERE task_id=? AND member=? ORDER BY id DESC LIMIT 50`, tid, member)
	return row{"turns": turns, "messages": messages, "more": more, "member": member}, err
}

// Read the committed call, not the (possibly deleted) forum copy. Never
// expose drafts or rejected submissions as reports.
func (a *App) taskReports(r *http.Request) (any, error) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	reports, err := query(a.db, `SELECT c.id,c.author,c.created,t.round,t.part,m.nickname,
 json_extract(c.arguments,'$.title') AS title,json_extract(c.arguments,'$.body') AS body,
 json_extract(c.result,'$.id') AS post_id
 FROM calls c LEFT JOIN agent_turns t ON t.id=c.trace_id AND t.task_id=c.task_id
 LEFT JOIN members m ON m.task_id=c.task_id AND m.name=c.author
 WHERE c.task_id=? AND c.tool='submit_review' AND c.finished=1 AND (?=0 OR c.id<?)
 AND CASE WHEN json_valid(c.result) AND json_valid(c.arguments)
 THEN json_extract(c.result,'$.ok')=1 AND coalesce(json_extract(c.result,'$.submitted'),1)=1 END
 ORDER BY c.id DESC LIMIT 2`, id(r), before, before)
	if err != nil {
		return nil, err
	}
	if len(reports) == 0 {
		return row{"more": false}, nil
	}
	return row{"report": reports[0], "more": len(reports) > 1}, nil
}

func (a *App) turnView(r *http.Request) (any, error) {
	turn, _ := strconv.ParseInt(r.PathValue("turn"), 10, 64)
	rows, err := query(a.db, `SELECT * FROM agent_turns WHERE task_id=? AND id=?`, id(r), turn)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, sql.ErrNoRows
	}
	calls, err := query(a.db, `SELECT * FROM calls WHERE task_id=? AND trace_id=? ORDER BY id`, id(r), turn)
	if err != nil {
		return nil, err
	}
	result := rows[0]
	result["calls"] = calls
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, run := range a.runs {
		if run.task != id(r) {
			continue
		}
		member := int(result["member"].(int64))
		if member < len(run.sessions) {
			pendingDisplay(result, run.sessions[member].pending, true)
		}
		run.live.mu.Lock()
		if stream := run.live.streams[member]; stream != nil && stream.ID == turn {
			result["content"] = stream.Content.String()
			result["reasoning"] = stream.Reasoning.String()
			result["truncated"] = stream.Truncated
		}
		run.live.mu.Unlock()
		break
	}
	return result, nil
}
func pendingDisplay(v row, p *pendingTurn, full bool) {
	if p == nil || v["id"] != p.Trace {
		return
	}
	calls, _ := v["calls"].([]row)
	present := map[string]bool{}
	for _, c := range calls {
		present[c["call_id"].(string)] = true
	}
	for _, c := range p.Calls {
		if !present[c.CallID] {
			args := c.Arguments
			more := false
			if !full && len(args) > 2000 {
				args = clip(args, 2000)
				more = true
			}
			calls = append(calls, row{"call_id": c.CallID, "tool": c.Name, "arguments": args, "result": "", "finished": 0, "more_text": more})
		}
	}
	v["calls"] = calls
}
func (a *App) pauseJob(r *http.Request) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for cid, run := range a.runs {
		if run.task == id(r) {
			return true, a.endLocked(cid, "paused", "人工暂停，等待继续")
		}
	}
	return true, changed(a.db.Exec(`UPDATE tasks SET state='paused',detail='人工暂停',finished=unixepoch() WHERE id=? AND state='queued'`, id(r)))
}

type traceKey struct{}

func traceID(ctx context.Context) int64 { value, _ := ctx.Value(traceKey{}).(int64); return value }
func journalOutput(result string) string {
	if len(result) <= wire.MaxToolOutput {
		return result
	}
	return encode(row{"preview": clip(result, wire.MaxToolOutput), "truncated": true, "note": "完整工具结果保存在当前 Agent 内存缓冲，旧会话只保留预览"})
}
