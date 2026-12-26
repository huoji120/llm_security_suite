package desk

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

const sessionVersion = 3
const maxSessionBytes = 128 << 20

type memberView struct {
	Nickname         string `json:"nickname,omitempty"`
	Model            string `json:"model,omitempty"`
	ModelID          int64  `json:"model_id,omitempty"`
	Window           int    `json:"window,omitempty"`
	Name             string `json:"name"`
	State            string `json:"state"`
	Activity         string `json:"activity"`
	Updated          int64  `json:"updated"`
	Part             int    `json:"part"`
	Turn             int    `json:"turn"`
	Completed        int    `json:"completed"`
	Requests         int    `json:"requests"`
	Tokens           int64  `json:"tokens"`
	Input            int64  `json:"input"`
	Output           int64  `json:"output"`
	Estimated        bool   `json:"estimated"`
	SplitEstimated   bool   `json:"split_estimated"`
	Context          int64  `json:"context"`
	ContextEstimated bool   `json:"context_estimated"`
	Cached           int64  `json:"cached"`
	CacheInput       int64  `json:"cache_input"`
	CacheReports     int    `json:"cache_reports"`
	LastTools        string `json:"last_tools,omitempty"`
	LastResult       string `json:"last_result,omitempty"`
	Transport        string `json:"transport,omitempty"`
	Compactions      int    `json:"compactions"`
	Summaries        int    `json:"summaries"`
	Trims            int    `json:"trims"`
}

type boundary struct {
	Logged        int           `json:"logged,omitempty"`
	WaitChildren  bool          `json:"wait_children,omitempty"`
	GuardianTopic int64         `json:"guardian_topic,omitempty"`
	GuardianPost  int64         `json:"guardian_post,omitempty"`
	Pending       *pendingTurn  `json:"pending,omitempty"`
	MailSeen      []int64       `json:"mail_seen,omitempty"`
	Focus         string        `json:"focus,omitempty"`
	Round         int           `json:"round"`
	History       []llm.Message `json:"messages,omitempty"`
	NextTrim      int64         `json:"next_trim,omitempty"`
	Observed      int64         `json:"observed,omitempty"`
	Retired       []string      `json:"retired_calls,omitempty"`
}
type timelineEntry struct {
	At     int64  `json:"at"`
	Name   string `json:"name"`
	Action string `json:"action"`
}

// A checkpoint includes accepted model output and a validated pending batch,
// never partially generated tool arguments. UI transcripts are stored separately.
type sessionDoc struct {
	HistoryBytes  int64           `json:"history_bytes,omitempty"`
	RemoteVersion int             `json:"remote_version,omitempty"`
	Git           bool            `json:"git,omitempty"`
	AgentLimit    int             `json:"agent_limit,omitempty"`
	SummaryDone   bool            `json:"summary_done,omitempty"`
	Version       int             `json:"version"`
	Task          int64           `json:"task_id"`
	Project       int64           `json:"project_id"`
	Client        int64           `json:"client_id"`
	Source        wire.Source     `json:"source"`
	Model         string          `json:"model"`
	Window        int             `json:"window"`
	Threshold     int             `json:"threshold"`
	TrimThreshold int             `json:"trim_threshold"`
	TrimInterval  int             `json:"trim_interval"`
	State         string          `json:"state"`
	Saved         int64           `json:"saved"`
	Parts         int             `json:"parts"`
	Digest        string          `json:"digest,omitempty"`
	SHA           string          `json:"sha,omitempty"`
	Elapsed       int64           `json:"elapsed_ms"`
	Calls         int64           `json:"call_count"`
	Members       []memberView    `json:"members"`
	Events        []timelineEntry `json:"events"`
	Boundaries    []boundary      `json:"boundaries,omitempty"`
	Workspace     string          `json:"workspace,omitempty"`
	LegacyTokens  int64           `json:"legacy_tokens,omitempty"`
}
type liveSession struct {
	streams map[int]*turnStream
	mu      sync.Mutex
	doc     sessionDoc
	started time.Time
}

func memberName(i int) string {
	if i == 0 {
		return "主 Agent"
	}
	return fmt.Sprintf("子 Agent %02d", i)
}
func (s *liveSession) event(i int, action string) {
	m := &s.doc.Members[i]
	m.Updated = time.Now().Unix()
	m.Activity = action
	events := s.doc.Events
	if len(events) >= 100 {
		events = events[len(events)-99:]
	}
	s.doc.Events = append(events, timelineEntry{m.Updated, m.Name, action})
}
func (s *liveSession) copy(includeHistory bool) sessionDoc {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.doc
	doc.Saved = time.Now().Unix()
	doc.Elapsed += time.Since(s.started).Milliseconds()
	doc.Members = append([]memberView(nil), doc.Members...)
	doc.Events = append([]timelineEntry(nil), doc.Events...)
	if !includeHistory {
		doc.Boundaries = nil
		doc.Digest = ""
	}
	return doc
}
func (s *liveSession) begin(ctx context.Context, meter *meter, i, part, round int) (context.Context, func(llm.Delta) error) {
	s.mu.Lock()
	m := &s.doc.Members[i]
	m.State = "running"
	m.Part = part
	m.Turn = round + 1
	s.event(i, fmt.Sprintf("第 %d 轮 · 等待模型", round+1))
	base := *m
	s.mu.Unlock()
	ctx = llm.WithUsageObserver(ctx, func(u llm.UsageUpdate) {
		meter.observe(u)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.doc.State != "running" {
			return
		}
		// Appending members may have moved the slice since this request began.
		m := &s.doc.Members[i]
		m.Input = base.Input + u.InputTokens
		m.Output = base.Output + u.OutputTokens
		m.Tokens = base.Tokens + u.TotalTokens
		m.Estimated = base.Estimated || u.Estimated
		m.SplitEstimated = base.SplitEstimated || u.InputEstimated || u.OutputEstimated
		m.Context = u.TotalTokens
		m.ContextEstimated = u.Estimated
		m.Updated = time.Now().Unix()
		if u.Final {
			m.Requests++
			if u.CachedTokens != nil && !u.InputEstimated && u.InputTokens > 0 {
				m.Cached += *u.CachedTokens
				m.CacheInput += u.InputTokens
				m.CacheReports++
			}
		}
	})
	return ctx, func(delta llm.Delta) error {
		p := delta.Progress
		if p == nil || p.OutputTokens == 0 {
			return nil
		}
		activity := "模型生成中"
		if p.ToolTokens > 0 {
			activity = "生成工具调用"
		} else if p.ReasoningTokens > 0 {
			activity = "模型推理中"
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.doc.State == "running" {
			m := &s.doc.Members[i]
			m.Activity = activity
			m.Updated = time.Now().Unix()
		}
		return nil
	}
}
func (s *liveSession) commit(i int, r *reviewRun, done bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := &s.doc.Members[i]
	c := r.sessions[i]
	var tools []string
	for j := len(c.history) - 1; j >= 0 && c.history[j].Type == "function_call_output"; j-- {
		s.doc.Calls++
	}
	for j := len(c.history) - 1; j >= 0; j-- {
		msg := c.history[j]
		if msg.Type == "function_call_output" && len(tools) == 0 {
			continue
		}
		if msg.Type != "function_call" {
			break
		}
		tools = append(tools, msg.Name)
		if msg.Name == "submit_review" && completedResult(llm.FunctionCall{Name: msg.Name}, c.history[len(c.history)-1].Content) {
			var result struct{ Title, Body string }
			if json.Unmarshal([]byte(msg.Arguments), &result) == nil {
				m.LastResult = clip(result.Title+" · "+result.Body, 640)
			}
		}
	}
	for l, h := 0, len(tools)-1; l < h; l, h = l+1, h-1 {
		tools[l], tools[h] = tools[h], tools[l]
	}
	action := "工具格式修正"
	if len(tools) > 0 {
		m.LastTools = strings.Join(tools, " → ")
		action = m.LastTools
	} else if done {
		action = "完成"
	}
	if done {
		m.Completed++
		s.doc.Boundaries[i] = boundary{}
		if i != 0 {
			m.State = "completed"
		} else {
			m.State = "waiting"
		}
	} else {
		s.doc.Boundaries[i] = boundary{Logged: c.logged, Round: c.round + 1, History: c.history, NextTrim: c.nextTrim, Observed: c.observed, Retired: c.retired, Focus: c.focus, Pending: c.pending, MailSeen: c.mailSeen, WaitChildren: c.waitChildren, GuardianTopic: c.guardianTopic, GuardianPost: c.guardianPost}
		if i == 0 && c.waitChildren {
			m.State = "waiting"
			action = "等待子 Agent 完成"
		}
	}
	s.event(i, action)
}
func sessionName(id int64) string { return fmt.Sprintf("review-%d.json", id) }
func digestBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (a *App) saveSessionLocked(r *reviewRun, state string) error {
	if r.live == nil {
		return nil
	}
	s := r.live
	var count int64
	if err := a.db.QueryRow(`SELECT count(*) FROM calls WHERE task_id=?`, r.task).Scan(&count); err != nil {
		return err
	}
	s.mu.Lock()
	s.doc.Calls = count
	s.doc.State = state
	if state != "running" {
		for i := range s.doc.Members {
			m := &s.doc.Members[i]
			if m.State != "completed" {
				m.State = state
			}
		}
	}
	s.mu.Unlock()
	doc := s.copy(true)
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(b) > maxSessionBytes {
		return invalid("会话超过 128 MiB 上限")
	}
	f, err := os.CreateTemp(a.sessionDir, ".checkpoint-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(name, filepath.Join(a.sessionDir, sessionName(r.task))); err != nil {
		return err
	}
	_, err = a.db.Exec(`UPDATE tasks SET session_hash=?,history_bytes=? WHERE id=?`, digestBytes(b), doc.HistoryBytes, r.task)
	return err
}

// rewriteCheckpointModel moves a saved checkpoint onto a different primary
// model: the file's member binding and model identity change, and the stored
// hash is refreshed so a later restore accepts the new binding.
func (a *App) rewriteCheckpointModel(tid int64, modelName string, modelID int64) error {
	doc, err := a.readCheckpoint(tid)
	if err != nil {
		return err
	}
	if len(doc.Members) == 0 {
		return invalid("断点缺少成员记录，无法切换模型")
	}
	doc.Model = modelName
	doc.Members[0].Model = modelName
	doc.Members[0].ModelID = modelID
	if doc.Members[0].Window != 0 {
		doc.Members[0].Window = 0
	}
	doc.Window = 0
	doc.Threshold = 0
	doc.TrimThreshold = 0
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(b) > maxSessionBytes {
		return invalid("会话超过 128 MiB 上限")
	}
	if err := transaction(a.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE tasks SET session_hash=?,model_id=? WHERE id=?`, digestBytes(b), modelID, tid); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE members SET model_id=? WHERE task_id=? AND name=?`, modelID, tid, memberName(0))
		return err
	}); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(a.sessionDir, sessionName(tid)), b, 0644)
}
func (a *App) readCheckpoint(id int64) (sessionDoc, error) {
	var doc sessionDoc
	var sum string
	var calls int64
	if err := a.db.QueryRow(`SELECT session_hash,(SELECT count(*) FROM calls WHERE task_id=t.id) FROM tasks t WHERE id=?`, id).Scan(&sum, &calls); err != nil {
		return doc, err
	}
	b, err := readSessionFile(filepath.Join(a.sessionDir, sessionName(id)))
	if err != nil {
		return doc, err
	}
	if sum == "" || sum != digestBytes(b) || json.Unmarshal(b, &doc) != nil || doc.Version != sessionVersion || doc.Task != id {
		return doc, invalid("会话文件与本地记录不一致，无法载入")
	}
	if doc.Calls != calls && !a.pendingCallsMatch(id, doc, calls) {
		return doc, invalid("工具记录与会话断点不一致，不能安全续跑")
	}
	return doc, nil
}
func (a *App) newSession(w wire.Assignment, cid int64, model string, window int, restore bool) (*liveSession, error) {
	doc := sessionDoc{Version: sessionVersion, RemoteVersion: 1, Task: w.Task, Project: w.Project, Client: cid, Source: w.Source, Model: model, Window: window, State: "running"}
	if restore {
		prior, err := a.readCheckpoint(w.Task)
		if err != nil {
			return nil, err
		}
		if prior.Project != w.Project || prior.Source != w.Source || prior.Client != cid || prior.Model != model || prior.AgentLimit < 1 || len(prior.Members) == 0 || len(prior.Members) > prior.AgentLimit || len(prior.Boundaries) != len(prior.Members) {
			return nil, invalid("会话绑定已改变，请新建任务")
		}
		doc = prior
		// Older versions discarded the main boundary after the final report.
		// On explicit reopen, get a fresh manifest, retaining member history.
		if doc.SummaryDone {
			doc.SummaryDone = false
			doc.Members[0].Completed = 0
			doc.Members[0].State = "waiting"
			doc.Boundaries[0] = boundary{}
		}
		doc.Window = window
		doc.State = "running"
	} else {
		doc.Members = []memberView{{Model: model, Window: window}}
		doc.Boundaries = make([]boundary, 1)
	}
	for i := range doc.Members {
		m := &doc.Members[i]
		m.Name = memberName(i)
		if m.State != "completed" {
			m.State = "waiting"
			m.Activity = "等待客户端目录清单"
			if i > 0 {
				m.Activity = "等待继续复核"
			}
		}
	}
	return &liveSession{doc: doc, started: time.Now()}, nil
}
func (r *reviewRun) startSession(s wire.Submission) (wire.Assignment, error) {
	var ack wire.Assignment
	doc := &r.live.doc
	if doc.Parts != 0 && (doc.Digest == "" || doc.Digest != s.Digest || doc.Parts != s.Total || doc.SHA != s.SHA) {
		return ack, invalid("源文件或分片已改变，拒绝从旧断点恢复")
	}
	doc.Parts = s.Total
	doc.Digest = s.Digest
	doc.SHA = s.SHA
	doc.Git = s.Git
	// Two wire counters are phases of one primary, not separate agents.
	ack.Rounds = []int{0, 0}
	ack.Completed = []int{0, doc.Members[0].Completed}
	for i, c := range doc.Boundaries {
		if c.Logged < 0 || c.Logged > len(c.History) {
			return ack, invalid("历史记录游标无效")
		}
		r.sessions[i] = conversation{logged: c.Logged, round: c.Round, history: c.History, nextTrim: c.NextTrim, observed: c.Observed, retired: c.Retired, focus: c.Focus, pending: c.Pending, mailSeen: c.MailSeen, waitChildren: c.WaitChildren, guardianTopic: c.GuardianTopic, guardianPost: c.GuardianPost}
	}
	if ack.Completed[1] == doc.Parts {
		ack.Rounds[0] = r.sessions[0].round
	} else {
		ack.Rounds[1] = r.sessions[0].round
	}
	return ack, nil
}
func readSessionFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSessionBytes {
		return nil, invalid("会话文件不存在、不是常规文件或超过 128 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("会话文件已变更")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	if len(b) > maxSessionBytes {
		return nil, invalid("会话文件过大")
	}
	return b, err
}
