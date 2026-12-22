package desk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestFiniteAuditCompletionFlow(t *testing.T) {
	for _, mode := range []string{"text", "submit_review"} {
		t.Run(mode, func(t *testing.T) {
			a := workspace(t, t.TempDir())
			defer a.Close()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte("package demo"), 0600); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var toolChoice, system string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body row
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				toolChoice, _ = body["tool_choice"].(string)
				system = encode(body["input"])
				mu.Unlock()
				var output []row
				if mode == "text" {
					output = []row{{"type": "message", "role": "assistant", "content": []row{{"type": "output_text", "text": "审计完成：未发现新增漏洞"}}}}
				} else {
					output = []row{{"type": "function_call", "call_id": "finish", "name": "submit_review", "arguments": `{"title":"最终报告","body":"已完成审计"}`}}
				}
				_ = json.NewEncoder(w).Encode(row{"status": "completed", "id": "r1", "output": output, "usage": row{"total_tokens": 100}})
			}))
			defer provider.Close()
			worker := httptest.NewServer(a.WorkerHandler())
			defer worker.Close()
			request(t, a, "clients", row{"password": "finite-fixture"}, 200)
			c, err := reviewclient.New(reviewclient.Config{Server: worker.URL, Password: "finite-fixture", Name: "node", Projects: []reviewclient.Project{{Source: wire.Source{Name: "src", Type: "local"}, Path: dir}}}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = c.Cycle(context.Background()); err != nil {
				t.Fatal(err)
			}
			request(t, a, "models", row{"name": "m", "model": "demo", "endpoint": provider.URL, "protocol": "responses", "key": "fixture"}, 200)
			request(t, a, "projects", row{"client_id": 1, "name": "demo", "source": "src", "source_type": "local", "team": row{"model_id": 1, "agents": 1}}, 200)
			request(t, a, "tasks", row{"project_id": 1, "module": "review", "kind": "snapshot", "minutes": 0, "tokens": 0}, 200)
			if err = c.Cycle(context.Background()); err != nil {
				t.Fatal(err)
			}
			var state, prompt string
			var infinite int
			if err := a.db.QueryRow(`SELECT t.state,t.infinite,coalesce((SELECT body FROM prompts WHERE scope='code' ORDER BY id DESC LIMIT 1),'') FROM tasks t WHERE t.id=1`).Scan(&state, &infinite, &prompt); err != nil {
				t.Fatal(err)
			}
			if state != "completed" || infinite != 0 {
				t.Fatalf("finite task did not complete: state=%s infinite=%d", state, infinite)
			}
			doc := request(t, a, "sessions/web/review-1.json", nil, 200)
			if doc["state"] != "completed" || doc["summary_done"] != true {
				t.Fatal(doc)
			}
			mu.Lock()
			choice, sys := toolChoice, system
			mu.Unlock()
			if choice != "auto" || !strings.Contains(sys, "普通审计模式") || strings.Contains(sys, "无限审计模式") {
				t.Fatalf("finite request prompt/tool choice wrong: choice=%q", choice)
			}
			if mode == "submit_review" {
				var result string
				if err := a.db.QueryRow(`SELECT result FROM calls WHERE task_id=1 AND tool='submit_review'`).Scan(&result); err != nil || !strings.Contains(result, "任务已结束") {
					t.Fatal(result, err)
				}
			}
			// Completed finite tasks can be reopened and switched to infinite mode.
			request(t, a, "sessions/web/review-1.json/resume", row{"minutes": 0, "tokens": 0, "infinite": true}, 200)
			if err := a.db.QueryRow(`SELECT state,infinite FROM tasks WHERE id=1`).Scan(&state, &infinite); err != nil || state != "queued" || infinite != 1 {
				t.Fatalf("resume did not persist mode: %s %d %v", state, infinite, err)
			}
		})
	}
}

func TestInfiniteModePromptAndContinuation(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	var mu sync.Mutex
	var toolChoice, system string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body row
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		toolChoice, _ = body["tool_choice"].(string)
		system = encode(body["input"])
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"resp_primary","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"我先停一下"}]}]}`))
	}))
	defer backend.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'demo','alias','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,infinite) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),1,1,50000,1);`); err != nil {
		t.Fatal(err)
	}
	live := &liveSession{doc: sessionDoc{
		Version: sessionVersion, RemoteVersion: 1, Task: 1, Project: 1, Model: "demo", Window: 8000, State: "running",
		Members:    []memberView{{Name: memberName(0), Model: "demo", Window: 8000, State: "running"}},
		Boundaries: make([]boundary, 1),
	}}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	run := &reviewRun{
		task: 1, live: live, ctx: ctx, limit: 1, window: 8000, infinite: true,
		policy:   contextPolicy{Trigger: "threshold", First: "server", Keep: 1, TrimPercent: 10, TrimInterval: 5},
		meter:    &meter{limit: 50000, cancel: cancel, last: map[uint64]int64{}, save: func(int64) error { return nil }},
		sessions: make([]conversation, 1),
	}
	run.model = llm.NewOpenAIClient(config.OpenAIConfig{BaseURL: backend.URL, Model: "demo", APIKey: "fixture", APIInterface: "responses", TimeoutSeconds: 3})
	done, err := a.turn(run, 0, memberName(0), "源码清单", false, 1)
	if err != nil || done {
		t.Fatalf("infinite primary text-only stop ended task: done=%v err=%v", done, err)
	}
	history := run.sessions[0].history
	if len(history) == 0 || history[len(history)-1].Content != continueAuditPrompt {
		t.Fatalf("missing infinite continuation prompt: %+v", history)
	}
	mu.Lock()
	choice, sys := toolChoice, system
	mu.Unlock()
	if choice != "required" || !strings.Contains(sys, "无限审计模式") || strings.Contains(sys, "普通审计模式") {
		t.Fatalf("infinite request prompt/tool choice wrong: choice=%q", choice)
	}
}

func TestScheduledTaskAndProjectModeSettings(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	const sha = "1111111111111111111111111111111111111111"
	if _, err := a.db.Exec(`INSERT INTO clients(id,name,pairing_key,password_hash,group_name,note,enabled,last_seen,remote_api,conversation_api) VALUES(1,'node','',x'','g','',1,unixepoch(),1,1);
INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env,api_key) VALUES(1,'m','http://model.invalid','m','responses','high',0,'','fixture');
INSERT INTO projects(id,name,source,branch,source_type,client_id,model_id,agents,agent_models,minutes,tokens,calls_limit,infinite,schedule_minutes,next_schedule,auto_update,cursor) VALUES(1,'demo','https://github.com/example/project.git','main','git',1,1,2,'[1]',20,200000,300,1,10,4102444800,1,'');`); err != nil {
		t.Fatal(err)
	}
	runSchedule := func(update func()) {
		t.Helper()
		a.mu.Lock()
		defer a.mu.Unlock()
		if update != nil {
			update()
		}
		a.scheduleDueLocked()
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	runSchedule(func() { exec(`UPDATE projects SET next_schedule=0 WHERE id=1`) })
	var tid int64
	var kind, origin, taskSHA string
	var infinite int
	if err := a.db.QueryRow(`SELECT id,kind,origin,sha,infinite FROM tasks WHERE project_id=1`).Scan(&tid, &kind, &origin, &taskSHA, &infinite); err != nil {
		t.Fatal(err)
	}
	if kind != "snapshot" || origin != "schedule" || taskSHA != "" || infinite != 1 {
		t.Fatalf("scheduled task wrong: %s %s %q %d", kind, origin, taskSHA, infinite)
	}
	// A due but still pending scheduled task is skipped, not stacked.
	runSchedule(func() { exec(`UPDATE projects SET next_schedule=0 WHERE id=1`) })
	var count int
	var scheduleError string
	if err := a.db.QueryRow(`SELECT (SELECT count(*) FROM tasks WHERE project_id=1),schedule_error FROM projects WHERE id=1`).Scan(&count, &scheduleError); err != nil || count != 1 || !strings.Contains(scheduleError, "仍在执行") {
		t.Fatalf("pending scheduled task stacked: count=%d err=%q %v", count, scheduleError, err)
	}
	// Without auto-update, use the synced cursor instead of the live branch tip.
	runSchedule(func() {
		exec(`UPDATE tasks SET state='completed' WHERE id=?`, tid)
		exec(`UPDATE projects SET auto_update=0,cursor=?,next_schedule=0,schedule_error='' WHERE id=1`, sha)
	})
	var nextSHA string
	if err := a.db.QueryRow(`SELECT sha FROM tasks WHERE project_id=1 ORDER BY id DESC LIMIT 1`).Scan(&nextSHA); err != nil || nextSHA != sha {
		t.Fatalf("cursor snapshot sha=%q err=%v", nextSHA, err)
	}
	// Scheduled snapshots repeat on the next interval even for the same commit.
	runSchedule(func() {
		exec(`UPDATE tasks SET state='completed' WHERE project_id=1`)
		exec(`UPDATE projects SET next_schedule=0 WHERE id=1`)
	})
	// Without a cursor, report a configuration error instead of scanning an unknown revision.
	runSchedule(func() {
		exec(`UPDATE tasks SET state='completed' WHERE project_id=1`)
		exec(`UPDATE projects SET auto_update=0,cursor='',next_schedule=0,schedule_error='' WHERE id=1`)
	})
	if err := a.db.QueryRow(`SELECT (SELECT count(*) FROM tasks WHERE project_id=1),schedule_error FROM projects WHERE id=1`).Scan(&count, &scheduleError); err != nil || count != 3 || !strings.Contains(scheduleError, "尚未同步") {
		t.Fatalf("missing cursor guard: count=%d err=%q %v", count, scheduleError, err)
	}

	// Manual tasks default to finite mode and can opt into infinite mode.
	request(t, a, "tasks", row{"project_id": 1, "module": "review", "kind": "snapshot", "minutes": 1, "tokens": 0, "calls": 0}, 200)
	request(t, a, "tasks", row{"project_id": 1, "module": "review", "kind": "snapshot", "minutes": 1, "tokens": 0, "calls": 0, "infinite": true}, 200)
	if err := a.db.QueryRow(`SELECT infinite FROM tasks ORDER BY id DESC LIMIT 1`).Scan(&infinite); err != nil || infinite != 1 {
		t.Fatal(infinite, err)
	}
	var finite int
	if err := a.db.QueryRow(`SELECT infinite FROM tasks ORDER BY id DESC LIMIT 1 OFFSET 1`).Scan(&finite); err != nil || finite != 0 {
		t.Fatal(finite, err)
	}

	// Project automation saves schedule, branch auto-update and infinite mode.
	request(t, a, "projects/1/automation", row{"minutes": 0, "tokens": 0, "calls": 0, "interval": 0, "schedule": -1}, 400)
	request(t, a, "projects/1/automation", row{"minutes": 5, "tokens": 0, "calls": 0, "interval": 0, "schedule": 15, "auto_update": true, "infinite": true}, 200)
	var schedule, autoUpdate, projectInfinite int
	var nextSchedule int64
	if err := a.db.QueryRow(`SELECT schedule_minutes,auto_update,infinite,next_schedule FROM projects WHERE id=1`).Scan(&schedule, &autoUpdate, &projectInfinite, &nextSchedule); err != nil || schedule != 15 || autoUpdate != 1 || projectInfinite != 1 || nextSchedule != 0 {
		t.Fatalf("automation settings wrong: %d %d %d %d %v", schedule, autoUpdate, projectInfinite, nextSchedule, err)
	}
	state := request(t, a, "state", nil, 200)
	p := state["projects"].([]any)[0].(row)
	if p["schedule_minutes"] != float64(15) || p["auto_update"] != float64(1) || p["infinite"] != float64(1) {
		t.Fatal(p)
	}
}
