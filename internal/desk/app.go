package desk

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Only advertise job types supported by the review client.
type module struct {
	Name  string            `json:"name"`
	Kinds map[string]string `json:"kinds"`
}

type App struct {
	db          *sql.DB
	sessionDir  string
	workerSalt  []byte
	memoryRoot  *os.Root
	dreamWake   chan string
	dreamMu     sync.Mutex
	dreamCancel context.CancelFunc
	legacyDir   string
	modules     map[string]module
	ctx         context.Context
	stop        context.CancelFunc
	wg          sync.WaitGroup
	mu          sync.Mutex
	runs        map[int64]*reviewRun
	checks      map[int64]*directoryRequest
}

func token() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func (a *App) Done() <-chan struct{} { return a.ctx.Done() }
func Open(parent context.Context, dir, initialPrompt string) (*App, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "desk.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if err = transaction(db, func(tx *sql.Tx) error {
		for _, col := range []struct{ table, name, definition string }{
			{"models", "api_key", "TEXT NOT NULL DEFAULT ''"},
			{"models", "max_output_tokens", "INTEGER NOT NULL DEFAULT 32768"},
			{"models", "max_context_tokens", "INTEGER NOT NULL DEFAULT 512000"},
			{"models", "temperature", "REAL NOT NULL DEFAULT 1"},
			{"models", "top_p", "REAL NOT NULL DEFAULT 1"},
			{"models", "continuation", "INTEGER NOT NULL DEFAULT 0"},
			{"tasks", "calls_limit", "INTEGER NOT NULL DEFAULT 10000"},
			{"tasks", "calls_used", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "calls_limit", "INTEGER NOT NULL DEFAULT 10000"},
			{"projects", "infinite", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "schedule_minutes", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "next_schedule", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "schedule_error", "TEXT NOT NULL DEFAULT ''"},
			{"projects", "auto_update", "INTEGER NOT NULL DEFAULT 0"},
			{"tasks", "infinite", "INTEGER NOT NULL DEFAULT 0"},
			{"tasks", "session_hash", "TEXT NOT NULL DEFAULT ''"},
			{"tasks", "history_bytes", "INTEGER NOT NULL DEFAULT 0"},
			{"agent_turns", "compression", "TEXT NOT NULL DEFAULT ''"},
			{"calls", "arguments", "TEXT NOT NULL DEFAULT ''"},
			{"calls", "result", "TEXT NOT NULL DEFAULT ''"},
			{"calls", "trace_id", "INTEGER NOT NULL DEFAULT 0"},
			{"calls", "finished", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "agent_models", "TEXT NOT NULL DEFAULT '[]'"},
			{"tasks", "agent_models", "TEXT NOT NULL DEFAULT '[]'"},
			{"members", "model_id", "INTEGER REFERENCES models"},
			{"members", "nickname", "TEXT NOT NULL DEFAULT ''"},
			{"agent_turns", "failure", "TEXT NOT NULL DEFAULT ''"},
			{"members", "forum_subscribed", "INTEGER NOT NULL DEFAULT 1"},
			{"clients", "saved_password", "BLOB"},
			{"clients", "pair_version", "INTEGER NOT NULL DEFAULT 0"},
			{"clients", "directory_api", "INTEGER NOT NULL DEFAULT 0"},
			{"clients", "remote_api", "INTEGER NOT NULL DEFAULT 0"},
			{"clients", "conversation_api", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "directory", "INTEGER NOT NULL DEFAULT 0"},
			{"projects", "source_type", "TEXT NOT NULL DEFAULT 'git'"},
			{"projects", "client_id", "INTEGER REFERENCES clients"},
			{"tasks", "client_id", "INTEGER REFERENCES clients"},
			{"tasks", "source_type", "TEXT NOT NULL DEFAULT 'git'"},
			{"tasks", "prompt_text", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "cause", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "chain", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "author_task", "INTEGER"},
			{"findings", "author_member", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "review_decision", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "review_reason", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "duplicate_of", "INTEGER NOT NULL DEFAULT 0"},
			{"findings", "withdrawn_reason", "TEXT NOT NULL DEFAULT ''"},
			{"findings", "withdrawn_at", "INTEGER"},
			{"findings", "updated", "INTEGER"},
			{"findings", "source", "TEXT NOT NULL DEFAULT 'manual'"},
			{"guardian_risks", "title", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_risks", "acknowledged", "INTEGER NOT NULL DEFAULT 0"},
			{"prompts", "scope", "TEXT NOT NULL DEFAULT 'code'"},
			{"guardian_endpoints", "address", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_endpoints", "ports", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_endpoints", "source", "TEXT NOT NULL DEFAULT 'manual'"},
			{"guardian_assets", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_assets", "os", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_assets", "mac", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_assets", "ports", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_assets", "service_list", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_assets", "acknowledged", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_endpoints", "mac", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_endpoints", "services", "TEXT NOT NULL DEFAULT ''"},
			{"guardian_endpoints", "acknowledged", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_risks", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_endpoints", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_alerts", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_memory", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"guardian_forum_topics", "project_id", "INTEGER NOT NULL DEFAULT 0"},
			{"findings", "related_ids", "TEXT NOT NULL DEFAULT '[]'"},
			{"findings", "exploit", "TEXT NOT NULL DEFAULT ''"},
		} {
			var exists bool
			if e := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)`, col.table, col.name).Scan(&exists); e != nil {
				return e
			}
			if !exists {
				if _, e := tx.Exec("ALTER TABLE " + col.table + " ADD COLUMN " + col.name + " " + col.definition); e != nil {
					return e
				}
			}
		}
		if _, err := tx.Exec(`UPDATE tasks SET calls_used=(SELECT count(*) FROM calls WHERE calls.task_id=tasks.id) WHERE calls_used=0;
DROP INDEX IF EXISTS auto_commit;
CREATE UNIQUE INDEX IF NOT EXISTS auto_commit ON tasks(project_id,sha) WHERE origin!='manual' AND kind='commit';
CREATE UNIQUE INDEX IF NOT EXISTS guardian_asset_mac ON guardian_assets(project_id, mac) WHERE mac != '';
CREATE UNIQUE INDEX IF NOT EXISTS guardian_endpoint_mac ON guardian_endpoints(project_id, mac) WHERE mac != '';`); err != nil {
			return err
		}
		var networkCount int
		var networkID int64
		if err := tx.QueryRow(`SELECT count(*),coalesce(min(id),0) FROM projects WHERE source_type='network'`).Scan(&networkCount, &networkID); err != nil {
			return err
		}
		if networkCount == 1 && networkID > 0 {
			for _, table := range []string{"guardian_assets", "guardian_risks", "guardian_endpoints", "guardian_alerts", "guardian_memory", "guardian_forum_topics"} {
				if _, err := tx.Exec("UPDATE "+table+" SET project_id=? WHERE project_id=0", networkID); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`UPDATE guardian_risks SET acknowledged=coalesce((SELECT max(a.acknowledged) FROM guardian_alerts a WHERE a.kind='risk' AND a.project_id=guardian_risks.project_id AND (a.asset=guardian_risks.asset OR a.asset LIKE '%'||guardian_risks.asset||'%')),0)
 WHERE EXISTS(SELECT 1 FROM guardian_alerts a WHERE a.kind='risk' AND a.project_id=guardian_risks.project_id AND (a.asset=guardian_risks.asset OR a.asset LIKE '%'||guardian_risks.asset||'%'));
 DELETE FROM guardian_alerts WHERE kind='risk';`); err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO client_groups VALUES ('未分组');
			UPDATE clients SET group_name='未分组' WHERE trim(group_name)='';
			INSERT OR IGNORE INTO client_groups SELECT DISTINCT group_name FROM clients;`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE projects SET agent_models=json_array(model_id) WHERE model_id IS NOT NULL AND agents>1 AND agent_models='[]'`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DROP VIEW IF EXISTS online_projects;
		 CREATE VIEW online_projects AS
		 SELECT p.id FROM projects p JOIN clients c ON c.id=p.client_id
		 WHERE c.enabled=1 AND c.last_seen>=unixepoch()-30 AND
		 CASE WHEN p.source_type IN ('network','git') THEN c.remote_api AND c.conversation_api
		 WHEN p.directory THEN c.directory_api AND p.source_type='local'
		 ELSE EXISTS(SELECT 1 FROM json_each(c.catalog) s WHERE json_extract(s.value,'$.name')=p.source
		 AND json_extract(s.value,'$.type')=p.source_type AND coalesce(json_extract(s.value,'$.branch'),'')=p.branch) END`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE knowledge SET state='active' WHERE kind='skill' AND state='pending'`); err != nil {
			return err
		}
		if err := migrateForum(tx); err != nil {
			return err
		}
		if _, err := tx.Exec(forumMailSchema); err != nil {
			return err
		}
		if err := migrateContextPolicy(tx); err != nil {
			return err
		}
		// A connection observed by a previous process cannot prove liveness.
		if _, e := tx.Exec(`UPDATE clients SET last_seen=0 WHERE last_seen<>0`); e != nil {
			return e
		}
		_, e := tx.Exec(`UPDATE tasks SET state='interrupted',detail='旧任务没有绑定客户端，请重新运行',finished=unixepoch() WHERE state='queued' AND client_id IS NULL`)
		return e
	}); err != nil {
		db.Close()
		return nil, err
	}
	if err = seedPrompt(db, initialPrompt); err != nil {
		db.Close()
		return nil, err
	}
	ctx, stop := context.WithCancel(parent)
	a := &App{db: db, ctx: ctx, stop: stop, runs: make(map[int64]*reviewRun)}
	a.checks = make(map[int64]*directoryRequest)
	if err = db.QueryRow("SELECT salt FROM worker_salt WHERE id=1").Scan(&a.workerSalt); err != nil {
		stop()
		db.Close()
		return nil, err
	}
	a.sessionDir = filepath.Join(root, "sessions")
	a.legacyDir = "sessions"
	if err = os.MkdirAll(a.sessionDir, 0700); err != nil {
		stop()
		db.Close()
		return nil, err
	}
	a.modules = map[string]module{"review": {Name: "代码安全审查与漏洞挖掘", Kinds: map[string]string{"snapshot": "项目快照", "commit": "提交增量"}}}
	if err = a.openMemory(root); err != nil {
		stop()
		db.Close()
		return nil, err
	}
	a.dreamWake = make(chan string, 1)
	a.wg.Add(2)
	go a.expire()
	go a.dreamLoop()
	return a, nil
}
func (a *App) Close() { a.stop(); a.wg.Wait(); a.db.Close(); a.memoryRoot.Close() }

type row = map[string]any

func query(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, sqlText string, args ...any) ([]row, error) {
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	vals := make([]any, len(cols))
	ptr := make([]any, len(cols))
	for i := range ptr {
		ptr[i] = &vals[i]
	}
	out := []row{}
	for rows.Next() {
		if err = rows.Scan(ptr...); err != nil {
			return nil, err
		}
		r := make(row, len(cols))
		for i, k := range cols {
			r[k] = vals[i]
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func transaction(db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func changed(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return invalid("记录不存在或已变更")
	}
	return err
}

type invalid string

func (e invalid) Error() string { return string(e) }
func publicError(err error) string {
	var e invalid
	if errors.As(err, &e) {
		return e.Error()
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "未找到记录"
	}
	return fmt.Sprintf("操作失败 (%T)，请检查配置及数据是否重复", err)
}
