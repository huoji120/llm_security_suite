package desk

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/repository"
)

// Zero explicitly disables a budget. Omitted or null values must not
// silently remove the limits on a billable task.
type settings struct {
	Minutes  *int
	Tokens   *int64
	Calls    *int
	Infinite *bool `json:"infinite"`
	Model    *int64
}
type job struct {
	settings
	ID                int64 `json:"-"`
	ProjectID         int64 `json:"project_id"`
	Module, Kind, SHA string
	Prompt            string `json:"prompt"`
}

func (s settings) valid() bool {
	return s.Minutes != nil && *s.Minutes >= 0 && *s.Minutes <= 1440 &&
		s.Tokens != nil && *s.Tokens >= 0 && *s.Tokens <= 1_000_000_000 &&
		(s.Calls == nil || *s.Calls >= 0 && *s.Calls <= 1_000_000_000)
}
func (a *App) pullProject(r *http.Request) (any, error) {
	if id(r) <= 0 {
		return nil, invalid("项目无效")
	}
	var minutes int
	var tokens int64
	var calls int
	var typ string
	if err := a.db.QueryRow(`SELECT source_type,coalesce(minutes,30),coalesce(tokens,100000),coalesce(calls_limit,10000) FROM projects WHERE id=?`, id(r)).Scan(&typ, &minutes, &tokens, &calls); err != nil {
		return nil, invalid("项目不存在")
	}
	if typ != "git" {
		return nil, invalid("只有 Git 项目支持自动 git pull 最新")
	}
	j := job{settings: settings{Minutes: &minutes, Tokens: &tokens, Calls: &calls}, ProjectID: id(r), Module: "review", Kind: "snapshot"}
	var tid int64
	err := transaction(a.db, func(tx *sql.Tx) error {
		var err error
		tid, err = enqueue(tx, j, "manual")
		return err
	})
	return row{"id": tid}, err
}

func (a *App) create(r *http.Request) (any, error) {
	var j job
	if err := decode(r, &j); err != nil {
		return nil, err
	}
	j.Prompt = strings.TrimSpace(j.Prompt)
	if !text(j.Prompt, 65536) && j.Prompt != "" || !j.valid() || a.modules[j.Module].Kinds[j.Kind] == "" || j.ProjectID <= 0 {
		return nil, invalid("请检查任务类型、项目、模型、提示词与预算")
	}
	if j.Kind == "commit" && !repository.Commit.MatchString(j.SHA) {
		return nil, invalid("需要完整的 40 位提交 SHA")
	}
	if j.Kind == "snapshot" {
		j.SHA = ""
	}
	if j.Infinite == nil {
		finite := false
		j.Infinite = &finite
	}
	var tid int64
	err := transaction(a.db, func(tx *sql.Tx) error { var err error; tid, err = enqueue(tx, j, "manual"); return err })
	return row{"id": tid}, err
}
func enqueue(tx *sql.Tx, j job, origin string) (int64, error) {
	var tid int64
	var cid int64
	var typ, env string
	var hasKey bool
	var mid int64
	var limit int
	var projectCalls int
	var allowed string
	var projectInfinite bool
	err := tx.QueryRow(`SELECT p.client_id,p.source_type,m.key_env,m.api_key!='',p.model_id,p.agents,p.agent_models,p.calls_limit,p.infinite FROM projects p JOIN online_projects o ON o.id=p.id JOIN models m ON m.id=p.model_id JOIN clients c ON c.id=p.client_id AND c.remote_api AND c.conversation_api WHERE p.id=?`, j.ProjectID).Scan(&cid, &typ, &env, &hasKey, &mid, &limit, &allowed, &projectCalls, &projectInfinite)
	if err == sql.ErrNoRows {
		return 0, invalid("请配置主 Agent，并确认客户端已更新、在线且项目来源可用")
	}
	if err != nil {
		return 0, err
	}
	if !hasKey && os.Getenv(env) == "" {
		return 0, invalid("请先设置模型密钥")
	}
	if typ != "git" && j.Kind != "snapshot" {
		return 0, invalid("本地目录只支持项目快照")
	}
	calls := projectCalls
	if j.Calls != nil {
		calls = *j.Calls
	}
	infinite := projectInfinite
	if j.Infinite != nil {
		infinite = *j.Infinite
	}
	err = tx.QueryRow(`INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,agents,agent_models,minutes,tokens,calls_limit,client_id,source_type,prompt_id,prompt_text,infinite) VALUES(`+nextRecordID("tasks")+`,?,?,?,?,?,?,?,?,?,?,?,?,?,(SELECT MAX(id) FROM prompts WHERE scope='code'),?,?) ON CONFLICT DO NOTHING RETURNING id`, j.ProjectID, mid, j.Module, j.Kind, j.SHA, origin, limit, allowed, j.Minutes, j.Tokens, calls, cid, typ, j.Prompt, infinite).Scan(&tid)
	if errors.Is(err, sql.ErrNoRows) && origin != "manual" {
		err = tx.QueryRow(`SELECT id FROM tasks WHERE project_id=? AND sha=? AND origin!='manual'`, j.ProjectID, j.SHA).Scan(&tid)
	}
	return tid, err
}

var errBudget = invalid("已达到任务预算")

type meterKey struct{}

func meterFromContext(ctx context.Context) *meter {
	if m, ok := ctx.Value(meterKey{}).(*meter); ok {
		return m
	}
	return nil
}

func budgetContext(parent context.Context, minutes int) (context.Context, context.CancelCauseFunc) {
	if minutes == 0 {
		return context.WithCancelCause(parent)
	}
	timed, stop := context.WithTimeoutCause(parent, time.Duration(minutes)*time.Minute, errBudget)
	ctx, cancel := context.WithCancelCause(timed)
	return ctx, func(cause error) {
		cancel(cause)
		stop()
	}
}

func (a *App) cancelJob(r *http.Request) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for cid, run := range a.runs {
		if run.task == id(r) {
			return true, a.endLocked(cid, "cancelled", "")
		}
	}
	return true, changed(a.db.Exec("UPDATE tasks SET state='cancelled',finished=unixepoch() WHERE id=? AND state='queued'", id(r)))
}

type meter struct {
	mu                    sync.Mutex
	limit, total          int64
	callsLimit, callsUsed int64
	last                  map[uint64]int64
	cancel                context.CancelCauseFunc
	save                  func(int64) error
	updated               time.Time
}

func (m *meter) observe(u llm.UsageUpdate) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total += u.TotalTokens - m.last[u.RequestID]
	if u.Final {
		delete(m.last, u.RequestID)
	} else {
		m.last[u.RequestID] = u.TotalTokens
	}
	if m.limit > 0 && m.total >= m.limit {
		m.cancel(errBudget)
	}
	if u.Final || time.Since(m.updated) > time.Second {
		if err := m.save(m.total); err != nil {
			m.cancel(err)
		}
		m.updated = time.Now()
	}
}

// observeCall counts one tool invocation from a main or child Agent. It only
// updates in-memory state so callers can persist the increment inside an open
// transaction without risking a second database connection. The caller owns
// cancellation and may defer it until after the current batch is committed.
func (m *meter) observeCall() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	m.callsUsed++
	reached := m.callsLimit > 0 && m.callsUsed >= m.callsLimit
	m.mu.Unlock()
	return reached
}
