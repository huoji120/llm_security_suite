package desk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/repository"
	wire "code-review-agent/internal/reviewwire"
)

// One client owns one assignment at a time. The management plane owns model
// requests and queues tool commands; source files and Python remain client-side.
type reviewRun struct {
	task          int64
	assignment    wire.Assignment
	ctx           context.Context
	cancel        context.CancelCauseFunc
	model         llm.ToolClient
	meter         *meter
	live          *liveSession
	continuation  bool
	policy        contextPolicy
	chat          bool
	inline        bool
	parts         int
	clientID      int64
	limit, window int
	allowed       map[int64]agentModel
	busy          bool
	guardian      bool
	childDone     map[int]chan struct{}
	sessions      []conversation
	remote        *remoteQueue
	infinite      bool
}

func (a *App) WorkerHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/worker" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == "GET" {
			_, _ = w.Write(a.workerSalt)
			return
		}
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		tag := r.Header.Get("X-Review-Client")
		if len(tag) != 64 {
			w.WriteHeader(401)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		a.mu.Lock()
		var key string
		var cid int64
		if err := a.db.QueryRow(`SELECT id,pairing_key FROM clients WHERE password_hash=? AND enabled=1`, tag).Scan(&cid, &key); err != nil {
			a.mu.Unlock()
			if errors.Is(err, sql.ErrNoRows) {
				w.Header().Set("X-Review-Auth", "rejected")
				w.WriteHeader(http.StatusUnauthorized)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		s, nonce, err := wire.Open(key, b)
		if err != nil {
			a.mu.Unlock()
			w.WriteHeader(401)
			return
		}
		if err = changed(a.db.Exec(`INSERT OR IGNORE INTO receipt(client_id,nonce) VALUES(?,?)`, cid, nonce)); err != nil {
			a.mu.Unlock()
			var duplicate invalid
			if errors.As(err, &duplicate) {
				w.WriteHeader(401)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		var reply wire.Assignment
		if s.Event == "section" || s.Event == "summary" {
			work, e := a.prepareLocked(cid, s, &reply)
			a.mu.Unlock()
			err = e
			if err == nil {
				err = work()
			}
		} else {
			reply, err = a.recordLocked(cid, s)
			a.mu.Unlock()
		}
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		data, err := wire.SealReply(key, nonce, reply)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write(data)
	})
}

var errStale = errors.New("assignment no longer active")

func (a *App) recordLocked(cid int64, s wire.Submission) (wire.Assignment, error) {
	var empty wire.Assignment
	run := a.runs[cid]
	if s.Event == "directory_result" {
		q := a.checks[cid]
		if q != nil && q.status == "" && q.check.ID == s.CheckID && s.CheckStatus != "" {
			q.status = s.CheckStatus
			q.expires = time.Now().Add(10 * time.Minute)
			close(q.done)
		}
		return empty, nil
	}
	if s.Event == "offline" {
		a.clearCheckLocked(cid)
		if _, err := a.db.Exec(`UPDATE clients SET last_seen=0 WHERE id=?`, cid); err != nil {
			return empty, err
		}
		return empty, a.interruptLocked(cid, "客户端离线（请确认客户端已启动并连接本管理端）")
	}
	if s.Event == "next" {
		if run != nil || !text(s.Name, 120) || len(s.Catalog) > 100 || s.Catalog == nil || (s.Platform != "windows" && s.Platform != "linux" && s.Platform != "darwin") {
			return empty, errStale
		}
		for _, src := range s.Catalog {
			if src.Directory || !text(src.Name, 120) || len(src.Branch) > 200 || !(src.Type == "git" && src.Branch != "" || src.Type == "local" && src.Branch == "") {
				return empty, errStale
			}
		}
		if _, err := a.db.Exec(`UPDATE clients SET last_seen=unixepoch(),name=?,platform=?,catalog=?,directory_api=?,remote_api=?,conversation_api=? WHERE id=?`, s.Name, s.Platform, encode(s.Catalog), s.DirectoryAPI, s.RemoteAPI, s.ConversationAPI, cid); err != nil {
			return empty, err
		}
		if !s.DirectoryAPI {
			a.clearCheckLocked(cid)
		}
		var w wire.Assignment
		var err error
		if s.RemoteAPI && s.ConversationAPI {
			w, err = a.assignLocked(cid, s.Catalog, s.DirectoryAPI)
		}
		w.Check = a.pendingCheckLocked(cid)
		return w, err
	}
	if run == nil || run.task != s.Task {
		if s.Event == "finish" && s.Task > 0 {
			var state string
			if e := a.db.QueryRow(`SELECT state FROM tasks WHERE id=? AND client_id=?`, s.Task, cid).Scan(&state); e == nil && state == "completed" {
				return empty, nil
			}
		}
		return empty, errStale
	}
	if run.ctx.Err() != nil {
		return empty, a.failLocked(cid, run, context.Cause(run.ctx))
	}
	switch s.Event {
	case "remote_poll", "remote_result":
		if run.remote == nil {
			return empty, errStale
		}
		command, err := run.remote.poll(s.Result)
		empty.Remote = command
		_, _ = a.db.Exec(`UPDATE clients SET last_seen=unixepoch() WHERE id=?`, cid)
		return empty, err
	case "heartbeat":
		_, err := a.db.Exec(`UPDATE clients SET last_seen=unixepoch() WHERE id=?`, cid)
		empty.Check = a.pendingCheckLocked(cid)
		return empty, err
	case "start":
		if run.task == 0 || run.parts != 0 || s.Total < 1 || s.Total > 2048 {
			return empty, errStale
		}
		if run.assignment.Source.Type == "git" && (!repository.Commit.MatchString(s.SHA) || run.assignment.Kind == "commit" && s.SHA != run.assignment.SHA) || run.assignment.Source.Type == "local" && s.SHA != "" {
			return empty, errStale
		}
		run.parts = s.Total
		run.sessions = make([]conversation, run.limit)
		ack, err := run.startSession(s)
		if err != nil {
			return empty, a.failLocked(cid, run, err)
		}
		if err = changed(a.db.Exec(`UPDATE tasks SET sha=? WHERE id=? AND state='running'`, s.SHA, run.task)); err != nil {
			return empty, a.failLocked(cid, run, err)
		}
		if err = a.saveSessionLocked(run, "running"); err != nil {
			return empty, a.failLocked(cid, run, err)
		}
		return ack, nil
	case "finish":
		if s.Project != run.assignment.Project {
			return empty, errStale
		}
		if run.task == 0 {
			defer a.releaseLocked(cid)
			return empty, a.syncProject(cid, run.assignment, s)
		}
		if s.Failure == "" {
			s.Failure = "客户端提前结束"
		}
		return empty, a.endLocked(cid, "paused", clip(s.Failure+" · 任务已暂停，手动继续运行", 512))
	}
	return empty, errStale
}
func (a *App) assignLocked(cid int64, catalog []wire.Source, directoryAPI bool) (wire.Assignment, error) {
	var w wire.Assignment
	var mid, limit, callsLimit, callsUsed int64
	var infinite bool
	err := a.db.QueryRow(`SELECT t.id,p.id,p.source,p.source_type,p.branch,p.directory,t.kind,t.sha,t.agents,t.minutes,t.model_id,t.tokens,t.calls_limit,t.calls_used,t.infinite FROM tasks t JOIN projects p ON p.id=t.project_id WHERE t.state='queued' AND t.client_id=? AND p.client_id=t.client_id ORDER BY t.id LIMIT 1`, cid).Scan(&w.Task, &w.Project, &w.Source.Name, &w.Source.Type, &w.Source.Branch, &w.Source.Directory, &w.Kind, &w.SHA, &w.Agents, &w.Minutes, &mid, &limit, &callsLimit, &callsUsed, &infinite)
	if err == sql.ErrNoRows {
		w.Kind = "poll"
		w.Minutes = 3
		err = a.db.QueryRow(`SELECT id,source,source_type,branch,cursor FROM projects WHERE client_id=? AND source_type='git' AND interval>0 AND next_poll<=unixepoch() ORDER BY next_poll,id LIMIT 1`, cid).Scan(&w.Project, &w.Source.Name, &w.Source.Type, &w.Source.Branch, &w.Cursor)
		if err == sql.ErrNoRows {
			return wire.Assignment{}, nil
		}
	}
	if err != nil {
		return wire.Assignment{}, err
	}
	if w.Source.Directory && !directoryAPI {
		return wire.Assignment{}, nil
	}
	authorized := w.Source.Type == "network"
	if authorized {
		w.Scope = w.Source.Name
	}
	if w.Source.Type == "git" {
		authorized = repository.Valid(w.Source.Name, w.Source.Branch)
	}
	if !authorized && w.Source.Type != "git" {
		authorized = w.Source.Directory && w.Source.Type == "local" && w.Source.Branch == ""
		for _, s := range catalog {
			if s == w.Source {
				authorized = true
				break
			}
		}
	}
	if !authorized {
		if w.Task > 0 {
			_, err = a.db.Exec(`UPDATE tasks SET state='failed',detail='客户端已移除项目授权',finished=unixepoch() WHERE id=?`, w.Task)
		} else {
			_, err = a.db.Exec(`UPDATE projects SET next_poll=unixepoch()+interval*60,sync_error='客户端已移除项目授权' WHERE id=?`, w.Project)
		}
		return wire.Assignment{}, err
	}
	var used int64
	var restore bool
	var snapshot *liveSession
	var primary agentModel
	var policy contextPolicy
	allowed := map[int64]agentModel{}
	maxAgents := w.Agents
	if w.Task > 0 {
		w.RemoteAPI = true
		// The client sends only the metadata manifest. Source is read on demand.
		w.Agents = 1
		var raw string
		err = func() error {
			if maxAgents < 1 || maxAgents > 12 {
				return invalid("项目 Agent 预算无效")
			}
			if err := a.db.QueryRow(`SELECT used,session_hash!='',agent_models FROM tasks WHERE id=?`, w.Task).Scan(&used, &restore, &raw); err != nil {
				return err
			}
			var ids []int64
			if err := json.Unmarshal([]byte(raw), &ids); err != nil {
				return err
			}
			policy, err = a.policy()
			if err != nil {
				return err
			}
			primary, err = a.agentModel(mid)
			if err != nil {
				return err
			}
			for _, id := range ids {
				m := primary
				if id != mid {
					m, err = a.agentModel(id)
					if err != nil {
						return err
					}
				}
				allowed[id] = m
			}
			snapshot, err = a.newSession(w, cid, primary.name, primary.window, restore)
			if err != nil {
				return err
			}
			if restore && (snapshot.doc.AgentLimit != maxAgents || snapshot.doc.Members[0].ModelID != mid) {
				return invalid("主模型或 Agent 预算与断点不符")
			}
			snapshot.doc.AgentLimit = maxAgents
			snapshot.doc.Members[0].ModelID = mid
			snapshot.doc.Members[0].Window = primary.window
			return nil
		}()
		if err != nil {
			_, _ = a.db.Exec(`UPDATE tasks SET state='failed',detail=?,finished=unixepoch() WHERE id=?`, publicError(err), w.Task)
			return wire.Assignment{}, err
		}
	}
	ctx, cancel := budgetContext(a.ctx, w.Minutes)
	run := &reviewRun{task: w.Task, assignment: w, ctx: ctx, cancel: cancel, guardian: w.Source.Type == "network", remote: &remoteQueue{pending: map[string]*remoteWork{}}, infinite: infinite}
	if w.Task > 0 {
		run.live = snapshot
		run.clientID = cid
		run.limit = maxAgents
		run.allowed = allowed
		run.policy = policy
		run.useModel(primary)
		var persistedCalls int64
		if err := a.db.QueryRow(`SELECT count(*) FROM calls WHERE task_id=?`, w.Task).Scan(&persistedCalls); err != nil {
			return wire.Assignment{}, err
		}
		if persistedCalls > callsUsed {
			callsUsed = persistedCalls
		}
		run.meter = &meter{limit: limit, callsLimit: callsLimit, callsUsed: callsUsed, total: used, cancel: cancel, last: map[uint64]int64{}, save: func(n int64) error {
			_, e := a.db.Exec(`UPDATE tasks SET used=? WHERE id=? AND state='running'`, n, w.Task)
			return e
		}}
		run.ctx = context.WithValue(llm.WithParallelToolCalls(ctx), meterKey{}, run.meter)
		run.ctx = withInfinite(run.ctx, run.infinite)
		if run.guardian {
			run.ctx = withGuardianContext(run.ctx)
		}
		if restore && (run.live.doc.TrimThreshold != percentTokens(run.window, policy.TrimPercent) || run.live.doc.TrimInterval != percentTokens(run.window, policy.TrimInterval)) {
			for i := range run.live.doc.Boundaries {
				run.live.doc.Boundaries[i].NextTrim = 0
			}
		}
		run.live.doc.Threshold = policy.threshold(run.window)
		run.live.doc.TrimThreshold = percentTokens(run.window, policy.TrimPercent)
		run.live.doc.TrimInterval = percentTokens(run.window, policy.TrimInterval)
		if err = transaction(a.db, func(tx *sql.Tx) error {
			if err := changed(tx.Exec(`UPDATE tasks SET state='running',started=unixepoch() WHERE id=? AND state='queued'`, w.Task)); err != nil {
				return err
			}
			if restore {
				// The member row owns routing, subscription and pending mail. Never
				// manufacture a new identity when a saved primary cannot be matched.
				if err := changed(tx.Exec(`UPDATE members SET state='waiting' WHERE task_id=? AND name=? AND model_id=?`, w.Task, memberName(0), mid)); err != nil {
					return invalid("原主 Agent 或模型与断点不符，未创建替代成员")
				}
			} else if _, err := tx.Exec(`INSERT INTO members(task_id,name,state,model_id) VALUES(?,?,'waiting',?)`, w.Task, memberName(0), mid); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE members SET state='waiting' WHERE task_id=? AND name!=? AND state!='completed'`, w.Task, memberName(0))
			return err
		}); err != nil {
			cancel(err)
			return wire.Assignment{}, err
		}
	}
	a.runs[cid] = run
	if w.Task > 0 && !restore {
		if e := a.saveSessionLocked(run, "running"); e != nil {
			return wire.Assignment{}, a.failLocked(cid, run, e)
		}
	}
	return w, nil
}
func (a *App) prepareLocked(cid int64, s wire.Submission, reply *wire.Assignment) (func() error, error) {
	run := a.runs[cid]
	if run == nil || run.task != s.Task || run.parts == 0 || run.ctx.Err() != nil {
		return nil, errStale
	}
	final := s.Event == "summary"
	input := s.Text
	if run.busy || s.Round != run.sessions[0].round || s.Round > 0 && s.Text != "" {
		return nil, errStale
	}
	completed := run.live.doc.Members[0].Completed
	if final {
		if s.Member != 0 || completed != run.parts || s.Part != 0 || s.Text != "" {
			return nil, errStale
		}
		if s.Round == 0 {
			rows, err := query(a.db, `SELECT p.id,p.task_id,p.author,p.title,substr(p.body,1,800) AS body,f.author AS pinned_by FROM visible_posts p LEFT JOIN forum_pins f ON f.post_id=p.id WHERE p.project_id=? AND p.parent IS NULL ORDER BY (p.task_id IS ?) DESC,f.post_id IS NOT NULL DESC,p.id DESC LIMIT 24`, run.assignment.Project, s.Task)
			if err != nil {
				return nil, err
			}
			input = fmt.Sprintf("当前任务 #%d，共 %d 个源码片段。项目论坛最多 24 条主题摘要，本次任务优先，其次置顶。其他任务内容仅作背景：%s", s.Task, run.parts, encode(rows))
		}
	} else {
		if s.Member != 1 || completed >= run.parts || s.Part != completed+1 || s.Round == 0 && !text(input, 32000) {
			return nil, errStale
		}
		if run.guardian {
			input = fmt.Sprintf("授权内网评估范围：%s\n请按授权范围开展资产发现、服务识别和潜在漏洞发现。不得利用漏洞或访问范围外目标；发现弱口令成功、疑似可利用或需要进入系统/深度验证时，主 Agent 必须调用 request_approval 提交人工审核，收到“人审核通过，可以执行”后才能继续。", run.assignment.Scope)
		} else {
			input = fmt.Sprintf("源码片段 %d/%d\n%s", s.Part, run.parts, input)
		}
	}
	wait := run.sessions[0].waitChildren
	primaryState := "running"
	if wait {
		primaryState = "waiting"
	}
	if _, err := a.db.Exec(`UPDATE members SET state=CASE WHEN name=? THEN ? ELSE 'running' END WHERE task_id=? AND state!='completed'`, memberName(0), primaryState, run.task); err != nil {
		return nil, err
	}
	children, err := a.startChildrenLocked(run, s.Part)
	if err != nil {
		return nil, a.failLocked(cid, run, err)
	}
	run.busy = true
	return func() error {
		var err error
		if wait {
			err = a.waitForChildren(run, children)
		}
		var done bool
		if err == nil {
			done, err = a.turn(run, 0, memberName(0), input, final, s.Part)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.runs[cid] != run {
			return errStale
		}
		run.busy = false
		if err != nil || run.ctx.Err() != nil {
			if cause := context.Cause(run.ctx); cause != nil {
				err = cause
			}
			return a.failLocked(cid, run, err)
		}
		if done {
			if e := a.endLocked(cid, "completed", "模型已完成审计"); e != nil {
				return e
			}
			reply.More = false
			return nil
		}
		reply.More = true
		return nil
	}, nil
}
func (a *App) releaseLocked(cid int64) {
	r := a.runs[cid]
	r.cancel(context.Canceled)
	delete(a.runs, cid)
}
func (a *App) endLocked(cid int64, state, detail string) error {
	r := a.runs[cid]
	if r == nil {
		return errStale
	}
	a.releaseLocked(cid)
	if r.task == 0 {
		return nil
	}
	if r.live != nil && state == "completed" {
		r.live.mu.Lock()
		r.live.doc.SummaryDone = true
		r.live.mu.Unlock()
	}
	if err := a.saveSessionLocked(r, state); err != nil {
		state = "failed"
		detail = "无法保存 JSON 会话，请检查磁盘空间及目录权限"
	}
	return transaction(a.db, func(tx *sql.Tx) error {
		if state != "completed" {
			if _, err := tx.Exec(`UPDATE agent_turns SET state='interrupted' WHERE task_id=? AND state IN ('generating','ready','executing')`, r.task); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE members SET state=? WHERE task_id=? AND state IN ('running','waiting')`, state, r.task); err != nil {
			return err
		}
		return changed(tx.Exec(`UPDATE tasks SET state=?,detail=?,finished=unixepoch() WHERE id=? AND state='running'`, state, detail, r.task))
	})
}
func (a *App) failLocked(cid int64, r *reviewRun, err error) error {
	if errors.Is(context.Cause(r.ctx), errBudget) {
		_ = a.endLocked(cid, "budget", errBudget.Error())
	} else {
		_ = a.endLocked(cid, "paused", publicError(err)+" · 已保留断点，请手动继续")
	}
	return errStale
}

// Losing contact does not revoke the pairing or cancel unrelated queued
// work. A partially executed task remains available for checkpoint resume.
func (a *App) interruptLocked(cid int64, reason string) error {
	if a.runs[cid] == nil {
		return nil
	}
	return a.endLocked(cid, "paused", reason+" · 等待手动继续")
}
func (a *App) disconnectLocked(cid int64, reason string) error {
	a.clearCheckLocked(cid)
	if a.runs[cid] != nil {
		if err := a.endLocked(cid, "cancelled", reason); err != nil {
			return err
		}
	}
	_, err := a.db.Exec(`UPDATE tasks SET state='cancelled',detail=?,finished=unixepoch() WHERE client_id=? AND state='queued'`, reason, cid)
	return err
}
func (a *App) expire() {
	defer a.wg.Done()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
		a.mu.Lock()
		_, _ = a.db.Exec(`DELETE FROM receipt WHERE received<unixepoch()-125`)
		a.scheduleDueLocked()
		for cid, r := range a.runs {
			if r.ctx.Err() != nil {
				_ = a.failLocked(cid, r, context.Cause(r.ctx))
				continue
			}
			var live bool
			if err := a.db.QueryRow(`SELECT enabled AND last_seen>=unixepoch()-30 FROM clients WHERE id=?`, cid).Scan(&live); err == nil && !live {
				_ = a.interruptLocked(cid, "客户端心跳超时（请确认客户端进程仍在运行、网络可达管理端）")
			}
		}
		a.mu.Unlock()
	}
}
func (a *App) syncProject(cid int64, w wire.Assignment, s wire.Submission) error {
	err := transaction(a.db, func(tx *sql.Tx) error {
		j := job{ProjectID: w.Project, Module: "review", Kind: "commit"}
		if err := tx.QueryRow(`SELECT minutes,tokens FROM projects WHERE id=? AND client_id=? AND interval>0 AND cursor=?`, w.Project, cid, w.Cursor).Scan(&j.Minutes, &j.Tokens); err != nil {
			return err
		}
		if s.Failure != "" || !repository.Commit.MatchString(s.SHA) || len(s.Commits) > 1000 || s.SHA != w.Cursor && (len(s.Commits) == 0 || s.Commits[len(s.Commits)-1] != s.SHA) {
			return invalid("拉取失败，请检查分支历史和客户端日志")
		}
		for _, sha := range s.Commits {
			if !repository.Commit.MatchString(sha) {
				return invalid("提交无效")
			}
			j.SHA = sha
			if _, err := enqueue(tx, j, "schedule"); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE projects SET cursor=?,next_poll=unixepoch()+interval*60,sync_error='' WHERE id=?`, s.SHA, w.Project)
		return err
	})
	if err != nil {
		_, _ = a.db.Exec(`UPDATE projects SET next_poll=unixepoch()+interval*60,sync_error=? WHERE id=? AND client_id=? AND cursor=? AND interval>0`, publicError(err), w.Project, cid, w.Cursor)
	}
	return err
}
