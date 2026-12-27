package desk

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"code-review-agent/internal/config"
)

type endpoint func(*http.Request) (any, error)

// The desk is a loopback-only development UI. Reject DNS rebinding and
// requests from other browser origins, including other localhost ports.
func localDeskRequest(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().Unmap().IsLoopback() {
		return false
	}
	host := (&url.URL{Host: r.Host}).Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin" || site == "none"
}

func (a *App) Handler(site fs.FS, auth *WebAuth) http.Handler {
	mux := http.NewServeMux()
	auth.routes(mux)
	mux.Handle("GET /", http.FileServerFS(site))
	worker := a.WorkerHandler()
	mux.Handle("GET /worker", worker)
	mux.Handle("POST /worker", worker)
	endpoints := map[string]endpoint{
		"POST /api/shutdown": func(*http.Request) (any, error) { a.stop(); return true, nil },
		"GET /api/prompts":   a.prompts, "POST /api/prompts": a.savePrompt,
		"GET /api/state": a.state, "POST /api/models": a.model, "POST /api/projects": a.project,
		"POST /api/models/discover": a.discover, "POST /api/models/{id}/parameters": a.saveParameters,
		"POST /api/models/test": a.testModel, "POST /api/models/delete": a.deleteModel,
		"GET /api/python-tools": a.pythonTools, "POST /api/python-tools": a.pythonTools, "POST /api/python-tools/delete": a.deletePython,
		"GET /api/settings/context":        a.contextSettings,
		"POST /api/settings/context":       a.contextSettings,
		"POST /api/settings/context/probe": a.probeCompaction,
		"GET /api/sessions":                a.listSessions, "GET /api/sessions/{kind}/{file}": a.loadSession,
		"POST /api/sessions/{kind}/{file}/delete": a.deleteSession, "POST /api/sessions/web/{file}/resume": a.resumeSession,
		"POST /api/models/{id}/key": a.unlock, "POST /api/tasks": a.create, "POST /api/tasks/{id}/cancel": a.cancelJob,
		"GET /api/tasks/{id}":              a.detail,
		"POST /api/tasks/{id}/pause":       a.pauseJob,
		"POST /api/tasks/{id}/resume":      a.resumeTask,
		"GET /api/tasks/{id}/conversation": a.conversationView,
		"GET /api/tasks/{id}/history":      a.sessionHistory,
		"GET /api/tasks/{id}/reports":      a.taskReports,
		"GET /api/tasks/deletable":         a.deletableTasks,
		"POST /api/tasks/delete":           a.deleteTasks,
		"POST /api/projects/delete":        a.deleteProjects,
		"GET /api/tasks/{id}/turns/{turn}": a.turnView,
		"POST /api/tasks/{id}/messages":    a.sendMessage,
		"POST /api/sessions/delete":        a.deleteSessions,
		"GET /api/projects/{id}/posts":     a.projectForum, "POST /api/projects/{id}/posts": a.post,
		"POST /api/projects/{id}/posts/delete": a.deletePost,
		"POST /api/projects/{id}/pin":          a.pin,
		"POST /api/projects/{id}/boards":       a.createBoard,
		"POST /api/projects/{id}/topic":        a.updateTopic,
		"POST /api/dream":                      a.dream, "GET /api/dream/{id}": a.dreamSources, "POST /api/dream/{id}/undo": a.undoDream,
		"POST /api/memory": a.memoryAction, "GET /api/dream/settings": a.dreamSettings, "POST /api/dream/settings": a.dreamSettings,
		"GET /api/client-groups": a.clientGroups, "POST /api/client-groups": a.createClientGroup,
		"GET /api/clients": a.clients, "POST /api/clients": a.newClient, "POST /api/clients/{id}": a.clientState,
		"POST /api/clients/{id}/password":       a.clientPassword,
		"POST /api/clients/{id}/test-directory": a.testDirectory,
		"POST /api/projects/{id}/agents":        a.saveAgentPolicy,
		"POST /api/projects/{id}/bind":          a.bindProject,
		"GET /api/projects/{id}/findings":       a.findings, "POST /api/projects/{id}/findings": a.importFindings,
		"GET /api/findings":       a.allFindings,
		"POST /api/findings/{id}": a.transition, "GET /api/knowledge": a.knowledge, "POST /api/knowledge": a.note,
		"POST /api/knowledge/{id}": a.moderate, "POST /api/knowledge/batch": a.batchKnowledge, "POST /api/knowledge/delete": a.deleteKnowledge,
		"POST /api/projects/{id}/automation": a.automation, "POST /api/projects/{id}/pull": a.pullProject,
		"POST /api/projects/{id}/key": a.rotate, "POST /api/ci/{id}": a.trigger,
		"GET /api/guardian": a.guardianState, "POST /api/guardian": a.guardianMutate,
	}
	for route, fn := range endpoints {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if route != "POST /api/ci/{id}" {
				if !localDeskRequest(r) {
					authError(w, http.StatusForbidden, "工作台仅允许本机同源访问")
					return
				}
				if !auth.authenticated(r) {
					authError(w, http.StatusUnauthorized, "请登录工作台")
					return
				}
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
			result, err := fn(r)
			if err != nil {
				status := 400
				if errors.Is(err, errAuth) {
					status = 401
				}
				w.WriteHeader(status)
				result = row{"error": publicError(err)}
			}
			_ = json.NewEncoder(w).Encode(result)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}
func decode(r *http.Request, out any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return invalid("JSON 格式错误或请求过大")
	}
	return nil
}
func id(r *http.Request) int64  { v, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return v }
func text(s string, n int) bool { return strings.TrimSpace(s) != "" && len(s) <= n }
func (a *App) state(r *http.Request) (any, error) {
	models, err := query(a.db, `SELECT id,name,endpoint,model,protocol,effort,stream,key_env,api_key!='' AS has_key,max_output_tokens,max_context_tokens,temperature,top_p,continuation FROM models ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		m["ready"] = m["has_key"].(int64) != 0 || os.Getenv(m["key_env"].(string)) != ""
	}
	projects, err := query(a.db, `SELECT id,name,source,branch,source_type,directory,client_id,model_id,agents,agent_models,minutes,tokens,calls_limit,interval,next_poll,cursor,sync_error,ci_hash IS NOT NULL AS ci,infinite,schedule_minutes,next_schedule,schedule_error,auto_update,
 (SELECT name FROM clients WHERE id=p.client_id) AS client_name,
 EXISTS(SELECT 1 FROM online_projects o WHERE o.id=p.id) AS online,
 (SELECT count(*) FROM findings WHERE project_id=p.id AND state='open') AS unresolved,
 EXISTS(SELECT 1 FROM tasks WHERE project_id=p.id AND state IN ('running','queued')) AS busy,
 (SELECT count(*) FROM tasks WHERE project_id=p.id) AS total FROM projects p WHERE p.source_type!='network' ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		p["agent_models"] = json.RawMessage(p["agent_models"].(string))
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	pid, _ := strconv.ParseInt(r.URL.Query().Get("project"), 10, 64)
	tasks, err := query(a.db, "SELECT * FROM tasks WHERE module!='guardian' AND (?=0 OR id<?) AND (?=0 OR project_id=?) ORDER BY id DESC LIMIT 50", before, before, pid, pid)
	if err != nil {
		return nil, err
	}
	findingCounts, err := a.taskFindingCounts()
	if err != nil {
		return nil, err
	}
	attachFindingCounts(tasks, "id", findingCounts)
	counts, err := query(a.db, "SELECT state,count(*) AS count FROM tasks WHERE module!='guardian' GROUP BY state")
	if err != nil {
		return nil, err
	}
	return row{"tasks": tasks, "projects": projects, "models": models, "modules": a.modules, "counts": counts}, nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func (a *App) model(r *http.Request) (any, error) {
	var m struct {
		parameters
		Name, Endpoint, Model, Protocol, Effort, Key, Env string
		Stream                                            bool
		Continuation                                      *bool
	}
	if err := decode(r, &m); err != nil {
		return nil, err
	}
	base, err := modelBase(m.Endpoint)
	if err != nil {
		return nil, err
	}
	if err = m.defaults(m.Model, base); err != nil {
		return nil, err
	}
	if m.Effort == "" {
		m.Effort = "high"
	}
	m.Effort = config.NormalizeEffort(m.Effort)
	if !text(m.Name, 120) || !text(m.Model, 256) || (m.Protocol != "chat" && m.Protocol != "responses") || m.Effort == "" {
		return nil, invalid("模型参数无效")
	}
	if (m.Env != "" && !envName.MatchString(m.Env)) || ((m.Env == "" || m.Key != "") && !text(m.Key, 4096)) {
		return nil, invalid("请提供有效的密钥或环境变量名")
	}
	var mid int64
	continuation := base == "https://api.openai.com/v1"
	if m.Continuation != nil {
		continuation = *m.Continuation
	}
	err = a.db.QueryRow(`INSERT INTO models(name,endpoint,model,protocol,effort,stream,key_env,api_key,max_output_tokens,max_context_tokens,temperature,top_p,continuation) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, m.Name, base, m.Model, m.Protocol, m.Effort, m.Stream, m.Env, m.Key, *m.Output, *m.Context, *m.Temperature, *m.TopP, m.Protocol == "responses" && continuation).Scan(&mid)
	return row{"id": mid}, err
}

// Deleting a model keeps historical task records readable: tasks store
// model_id without a cascade, so a model still referenced by any task cannot
// be removed. Live project bindings are cleared instead of blocking.
func (a *App) deleteModel(r *http.Request) (any, error) {
	var v struct {
		ID      int64
		Confirm bool
	}
	if decode(r, &v) != nil || v.ID <= 0 || !v.Confirm {
		return nil, invalid("请确认要删除的模型")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, run := range a.runs {
		if run.allowed[v.ID].model != nil {
			return nil, invalid("模型正被运行中的任务使用，请先停止任务")
		}
	}
	var tasks int64
	if err := a.db.QueryRow(`SELECT count(*) FROM tasks WHERE model_id=?`, v.ID).Scan(&tasks); err != nil {
		return nil, err
	}
	if tasks > 0 {
		return nil, invalid("已有任务使用过此模型，暂不能删除；可新建模型替代")
	}
	return true, transaction(a.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM inline_support WHERE model_id=?`, v.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE dream_config SET model_id=NULL WHERE model_id=?`, v.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE projects SET model_id=NULL WHERE model_id=?`, v.ID); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM models WHERE id=?`, v.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return invalid("模型不存在")
		}
		return nil
	})
}
func (a *App) unlock(r *http.Request) (any, error) {
	var v struct{ Key string }
	if decode(r, &v) != nil || !text(v.Key, 4096) {
		return nil, invalid("请输入有效密钥")
	}
	return true, changed(a.db.Exec(`UPDATE models SET api_key=?,key_env='' WHERE id=?`, v.Key, id(r)))
}
func (a *App) project(r *http.Request) (any, error) {
	var p projectBinding
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if !text(p.Name, 120) {
		return nil, invalid("请填写项目名称")
	}
	return a.saveProject(0, p)
}
func (a *App) detail(r *http.Request) (any, error) {
	out := row{}
	callFields := "*"
	if r.URL.Query().Get("summary") == "1" {
		callFields = "id,author,tool,call_id,trace_id,finished,created"
	}
	for name, q := range map[string]string{
		"task": "SELECT * FROM tasks WHERE id=?", "members": "SELECT x.*,m.model FROM members x LEFT JOIN models m ON m.id=x.model_id WHERE x.task_id=? ORDER BY x.rowid",
		"calls":           "SELECT " + callFields + " FROM calls WHERE task_id=? ORDER BY id DESC LIMIT 100",
		"recommendations": "SELECT k.id,k.title,k.kind FROM recommendations r JOIN knowledge k ON r.knowledge_id=k.id WHERE task_id=?",
	} {
		rows, err := query(a.db, q, id(r))
		if err != nil {
			return nil, err
		}
		out[name] = rows
	}
	var projectName string
	_ = a.db.QueryRow(`SELECT p.name FROM tasks t JOIN projects p ON p.id=t.project_id WHERE t.id=?`, id(r)).Scan(&projectName)
	out["project_name"] = projectName
	return out, nil
}
func (a *App) findings(r *http.Request) (any, error) {
	return query(a.db, `SELECT * FROM findings WHERE project_id=? ORDER BY id DESC`, id(r))
}

// allFindings groups every project's findings for the aggregated 漏洞管理 view.
func (a *App) allFindings(r *http.Request) (any, error) {
	projects, err := query(a.db, `SELECT id,name FROM projects ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		rows, err := query(a.db, `SELECT * FROM findings WHERE project_id=? ORDER BY id DESC`, p["id"])
		if err != nil {
			return nil, err
		}
		p["findings"] = rows
	}
	return projects, nil
}

type findingImport struct {
	Title, Severity, Path, CWE, Evidence, Recommendation, Impact, Cause, Chain string
	Line                                                                       int
}

func (a *App) importFindings(r *http.Request) (any, error) {
	var list []findingImport
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, invalid("导入上限 4 MiB")
	}
	if json.Unmarshal(raw, &list) != nil {
		var report struct {
			Findings []findingImport `json:"findings"`
		}
		if json.Unmarshal(raw, &report) != nil {
			return nil, invalid("请使用 findings 报告或数组")
		}
		list = report.Findings
	}
	if len(list) == 0 {
		return nil, invalid("未找到漏洞记录")
	}
	var count int64
	err = transaction(a.db, func(tx *sql.Tx) error {
		for _, f := range list {
			f.Severity = strings.ToLower(f.Severity)
			switch f.Severity {
			case "critical", "high", "medium", "low", "info":
			default:
				return invalid("风险等级无效")
			}
			if !text(f.Title, 512) || f.Line < 0 {
				return invalid("标题或行号无效")
			}
			res, err := tx.Exec(`INSERT INTO findings(project_id,title,severity,path,line,evidence,recommendation,impact,cwe,cause,chain,source,state,updated) VALUES(?,?,?,?,?,?,?,?,?,?,?,'manual','open',unixepoch()) ON CONFLICT DO NOTHING`, id(r), f.Title, f.Severity, f.Path, f.Line, f.Evidence, f.Recommendation, f.Impact, f.CWE, f.Cause, f.Chain)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			count += n
		}
		return nil
	})
	return row{"count": count}, err
}
func (a *App) transition(r *http.Request) (any, error) {
	var v struct{ State string }
	if decode(r, &v) != nil || (v.State != "open" && v.State != "fixed" && v.State != "dismissed" && v.State != "accepted" && v.State != "withdrawn") {
		return nil, invalid("处理状态无效")
	}
	return true, changed(a.db.Exec("UPDATE findings SET state=? WHERE id=?", v.State, id(r)))
}
