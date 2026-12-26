package desk

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	wire "code-review-agent/internal/reviewwire"
)

func (a *App) listSessions(_ *http.Request) (any, error) {
	list, err := query(a.db, `SELECT 'web' kind,t.id task_id,'review-'||t.id||'.json' file,t.state,p.name project,m.model,t.model_id,t.used,t.tokens,t.calls_used,t.calls_limit,t.minutes,t.infinite,t.detail,
 coalesce(t.finished,t.started,t.created) updated,(SELECT count(*) FROM members x WHERE x.task_id=t.id AND x.state='running' AND t.state='running') running
 FROM tasks t JOIN projects p ON p.id=t.project_id JOIN models m ON m.id=t.model_id WHERE t.session_hash!='' AND p.source_type!='network' AND t.module!='guardian' ORDER BY t.id DESC`)
	if err != nil {
		return nil, err
	}
	// Do not open large historical transcripts while listing or refreshing.
	entries, err := os.ReadDir(a.legacyDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !sessionFilename(entry.Name()) || sessionID(entry.Name()) != 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		list = append(list, row{"kind": "legacy", "file": entry.Name(), "state": "history", "updated": info.ModTime().Unix(), "size": info.Size()})
	}
	findingCounts, err := a.taskFindingCounts()
	if err != nil {
		return nil, err
	}
	attachFindingCounts(list, "task_id", findingCounts)
	sort.SliceStable(list, func(i, j int) bool {
		if (list[i]["state"] == "running") != (list[j]["state"] == "running") {
			return list[i]["state"] == "running"
		}
		return list[i]["updated"].(int64) > list[j]["updated"].(int64)
	})
	return list, nil
}
func sessionFilename(f string) bool {
	return filepath.IsLocal(f) && filepath.Base(f) == f && !strings.ContainsAny(f, `:/\`) && !strings.HasPrefix(f, ".") && strings.HasSuffix(f, ".json")
}
func sessionID(file string) int64 {
	n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(file, "review-"), ".json"), 10, 64)
	if err != nil || n <= 0 || file != sessionName(n) {
		return 0
	}
	return n
}
func (a *App) loadSession(r *http.Request) (any, error) {
	file := r.PathValue("file")
	kind := r.PathValue("kind")
	if !sessionFilename(file) {
		return nil, invalid("无效会话名")
	}
	if kind == "legacy" {
		return a.readLegacy(file)
	}
	tid := sessionID(file)
	if kind != "web" || tid == 0 {
		return nil, invalid("无效会话")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, run := range a.runs {
		if run.task == tid {
			return run.live.copy(false), nil
		}
	}
	doc, err := a.readCheckpoint(tid)
	if err != nil {
		return nil, err
	}
	doc.Boundaries = nil
	doc.Digest = ""
	if err = a.db.QueryRow(`SELECT state FROM tasks WHERE id=?`, tid).Scan(&doc.State); err != nil {
		return nil, err
	}
	if doc.State != "running" {
		for i, m := range doc.Members {
			if m.State == "running" {
				doc.Members[i].State = doc.State
			}
		}
	}
	return doc, nil
}
func (a *App) deleteSession(r *http.Request) (any, error) {
	var v struct{ Confirm string }
	file := r.PathValue("file")
	if !sessionFilename(file) || decode(r, &v) != nil || v.Confirm != file {
		return nil, invalid("请确认会话文件名")
	}
	switch r.PathValue("kind") {
	case "legacy":
		if _, err := a.readLegacy(file); err != nil {
			return nil, err
		}
		return true, os.Remove(filepath.Join(a.legacyDir, file))
	case "web":
		tid := sessionID(file)
		if tid == 0 {
			return nil, invalid("无效会话")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return true, a.withSessionRemoval(func(tx *sql.Tx, stage func(string) error) error {
			if err := a.stageHistory(tx, tid, stage); err != nil {
				return err
			}
			if err := changed(tx.Exec(`UPDATE tasks SET session_hash='',history_bytes=0 WHERE id=? AND state NOT IN ('running','queued') AND session_hash!=''`, tid)); err != nil {
				return invalid("排队中、运行中或不存在的会话不可删除")
			}
			path := filepath.Join(a.sessionDir, file)
			st, err := os.Lstat(path)
			if err == nil {
				if !st.Mode().IsRegular() {
					return invalid("会话文件异常")
				}
				return stage(path)
			}
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		})
	default:
		return nil, invalid("无效会话类型")
	}
}
func (a *App) resumeSession(r *http.Request) (any, error) {
	tid := sessionID(r.PathValue("file"))
	var v settings
	if tid == 0 || decode(r, &v) != nil || !v.valid() {
		return nil, invalid("请设置本次时长和累计 Token 上限")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	doc, err := a.readCheckpoint(tid)
	if err != nil {
		return nil, err
	}
	if doc.RemoteVersion == 0 {
		return nil, invalid("旧源码上传会话只供回看，请新建远程读取任务")
	}
	if doc.AgentLimit == 0 {
		return nil, invalid("旧固定团队的断点仅供回看，请按项目 Agent 配置新建任务")
	}
	if doc.Parts > 0 && doc.Digest == "" {
		return nil, invalid("旧客户端未提供源码指纹，无法安全续跑")
	}
	// An explicit model switch overrides the stored checkpoint binding: the
	// task row moves to the new model while the conversation history is kept.
	switchID := int64(0)
	var switchEnv string
	var switchKey bool
	if v.Model != nil && *v.Model > 0 {
		if err := a.db.QueryRow(`SELECT id,key_env,api_key!='' FROM models WHERE id=?`, *v.Model).Scan(&switchID, &switchEnv, &switchKey); err != nil {
			return nil, invalid("要切换到的模型不存在")
		}
		var current int64
		if err := a.db.QueryRow(`SELECT model_id FROM tasks WHERE id=?`, tid).Scan(&current); err != nil {
			return nil, err
		}
		if switchID == current {
			return nil, invalid("新模型与当前模型相同")
		}
	}
	var cid, used, callsUsed, callsLimit int64
	var env, model string
	var key bool
	var src wire.Source
	err = a.db.QueryRow(`SELECT t.client_id,t.used,t.calls_used,t.calls_limit,p.source,p.source_type,p.branch,p.directory,m.model,m.key_env,m.api_key!='' FROM tasks t JOIN projects p ON p.id=t.project_id AND p.client_id=t.client_id JOIN online_projects o ON o.id=p.id JOIN clients c ON c.id=t.client_id AND c.conversation_api JOIN models m ON m.id=t.model_id WHERE t.id=? AND (t.state IN ('paused','failed','cancelled','interrupted','budget') OR (t.state='completed' AND ?))`, tid, doc.SummaryDone).Scan(&cid, &used, &callsUsed, &callsLimit, &src.Name, &src.Type, &src.Branch, &src.Directory, &model, &env, &key)
	if err != nil || doc.Client != cid || (switchID == 0 && doc.Model != model) || doc.Source != src {
		return nil, invalid("请确认原客户端在线且已更新重启，项目和模型未变更，且有可继续的会话")
	}
	if switchID != 0 {
		var newName string
		if err := a.db.QueryRow(`SELECT model FROM models WHERE id=?`, switchID).Scan(&newName); err != nil {
			return nil, err
		}
		// The checkpoint file and the task row both carry the old binding;
		// rewrite them together so the later restore accepts the new model.
		if err := a.rewriteCheckpointModel(tid, newName, switchID); err != nil {
			return nil, err
		}
		env, key = switchEnv, switchKey
	}
	if !key && os.Getenv(env) == "" {
		return nil, invalid("请先配置模型密钥")
	}
	if *v.Tokens > 0 && used >= *v.Tokens {
		return nil, invalid("累计 Token 上限必须高于已用量，或填 0 不限额")
	}
	calls := callsLimit
	if v.Calls != nil {
		calls = int64(*v.Calls)
	}
	if calls > 0 && callsUsed >= calls {
		return nil, invalid("工具调用次数上限必须高于已用量，或填 0 不限额")
	}
	return row{"id": tid}, changed(a.db.Exec(`UPDATE tasks SET state='queued',detail='',minutes=?,tokens=?,calls_limit=?,infinite=coalesce(?,infinite),finished=NULL WHERE id=? AND (state IN ('paused','failed','cancelled','interrupted','budget') OR (state='completed' AND ?))`, v.Minutes, v.Tokens, calls, optionalBool(v.Infinite), tid, doc.SummaryDone))
}

// The retired runner used different tools and identities. Load only inert
// display data; never submit legacy messages to a model or follow trace paths.
func (a *App) readLegacy(file string) (sessionDoc, error) {
	var doc sessionDoc
	data, err := readSessionFile(filepath.Join(a.legacyDir, file))
	if err != nil {
		return doc, err
	}
	type worker struct {
		Status struct {
			ID, Name, Status, Activity string
			Turn                       int
			LastTool                   string `json:"last_tool"`
		}
		Messages []struct{ Type, Name string }
	}
	var old struct {
		Version          int
		Workspace, Phase string
		Saved            string `json:"saved_at"`
		Workers          []worker
		Moderator        *worker
		Budget           struct {
			Used int64 `json:"used_tokens"`
		}
		Snapshot *struct{}
		Forum    []struct {
			Topic   string
			Name    string    `json:"agent_name"`
			Created time.Time `json:"created_at"`
		}
	}
	if json.Unmarshal(data, &old) != nil || old.Workspace == "" || !(old.Version == 2 && len(old.Workers) > 0 || old.Version == 0 && old.Snapshot != nil) {
		return doc, invalid("不支持的历史 JSON 会话")
	}
	doc.Version = old.Version
	doc.State = "history"
	doc.Workspace = old.Workspace
	doc.LegacyTokens = old.Budget.Used
	doc.Members = []memberView{}
	doc.Events = []timelineEntry{}
	if ts, e := time.Parse(time.RFC3339, old.Saved); e == nil {
		doc.Saved = ts.Unix()
	}
	if old.Moderator != nil {
		old.Workers = append(old.Workers, *old.Moderator)
	}
	for _, w := range old.Workers {
		status := w.Status
		if status.Name == "" {
			status.Name = status.ID
		}
		m := memberView{Name: status.Name, State: "history", Activity: status.Activity, Turn: status.Turn, LastTools: status.LastTool}
		for _, msg := range w.Messages {
			if msg.Type == "function_call" {
				m.LastTools = msg.Name
				doc.Calls++
			}
		}
		doc.Members = append(doc.Members, m)
	}
	for _, post := range old.Forum[max(0, len(old.Forum)-100):] {
		doc.Events = append(doc.Events, timelineEntry{post.Created.Unix(), post.Name, clip(post.Topic, 400)})
	}
	return doc, nil
}
