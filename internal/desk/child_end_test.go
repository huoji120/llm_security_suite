package desk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
)

func TestChildAgentLiveNoToolCompletion(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'demo','alias','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),2,1,50000,'running');
INSERT INTO members(task_id,name,state) VALUES(1,'主 Agent','running'),(1,'子 Agent 01','running');`); err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":"resp_child","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"子任务结束语"}]}]}`)
	}))
	defer backend.Close()
	live := &liveSession{doc: sessionDoc{
		Version: sessionVersion, RemoteVersion: 1, Task: 1, Project: 1, Model: "demo", Window: 8000, State: "running",
		Members: []memberView{
			{Name: memberName(0), Model: "demo", Window: 8000, State: "running"},
			{Name: memberName(1), Model: "demo", Window: 8000, State: "running"},
		},
		Boundaries: make([]boundary, 2),
	}}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	run := &reviewRun{
		task: 1, clientID: 1, live: live, ctx: ctx, limit: 2, window: 8000,
		policy:   contextPolicy{Trigger: "threshold", First: "server", Keep: 1, TrimPercent: 10, TrimInterval: 5},
		meter:    &meter{limit: 50000, cancel: cancel, last: map[uint64]int64{}, save: func(int64) error { return nil }},
		sessions: []conversation{{}, {focus: "检查登录逻辑"}},
	}
	run.model = llm.NewOpenAIClient(config.OpenAIConfig{BaseURL: backend.URL, Model: "demo", APIKey: "fixture", APIInterface: "responses", TimeoutSeconds: 3})
	a.mu.Lock()
	a.runs[1] = run
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.runs, 1)
		a.mu.Unlock()
	}()
	done, err := a.turn(run, 1, memberName(1), "源码片段", false, 1)
	if err != nil || !done {
		t.Fatalf("live child text-only end failed: done=%v err=%v", done, err)
	}
	if live.doc.Members[1].State != "completed" || live.doc.Members[1].LastResult != "子任务结束语" {
		t.Fatalf("child not marked completed with result: %+v", live.doc.Members[1])
	}
	var state string
	var completed int
	if err := a.db.QueryRow(`SELECT state,completed FROM members WHERE task_id=1 AND name=?`, memberName(1)).Scan(&state, &completed); err != nil || state != "completed" || completed != 1 {
		t.Fatalf("member row not completed: %s %d %v", state, completed, err)
	}
	var turnState string
	if err := a.db.QueryRow(`SELECT state FROM agent_turns WHERE task_id=1 AND member=1 ORDER BY id DESC LIMIT 1`).Scan(&turnState); err != nil || turnState != "completed" {
		t.Fatalf("turn state not completed: %s %v", turnState, err)
	}
}

func TestChildAgentEndsWithoutToolCall(t *testing.T) {
	for _, protocol := range []string{"responses", "chat"} {
		t.Run(protocol, func(t *testing.T) {
			a := workspace(t, t.TempDir())
			defer a.Close()
			if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'demo','alias','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),2,1,50000);`); err != nil {
				t.Fatal(err)
			}
			var toolChoice string
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body row
				_ = json.NewDecoder(r.Body).Decode(&body)
				if protocol == "responses" {
					if r.URL.Path != "/responses" || body["tool_choice"] == nil {
						t.Errorf("unexpected request: %s %v", r.URL.Path, body)
					}
					if s, _ := body["tool_choice"].(string); s != "" {
						toolChoice = s
					}
					io.WriteString(w, `{"id":"resp_child","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"复核完成：未发现额外漏洞"}]}]}`)
					return
				}
				if r.URL.Path != "/chat/completions" {
					t.Errorf("unexpected chat path: %s", r.URL.Path)
				}
				io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"复核完成：未发现额外漏洞"},"finish_reason":"stop"}]}`)
			}))
			defer backend.Close()

			live := &liveSession{doc: sessionDoc{
				Version: sessionVersion, RemoteVersion: 1, Task: 1, Project: 1, Model: "demo", Window: 8000, State: "running",
				Members: []memberView{
					{Name: memberName(0), Model: "demo", Window: 8000, State: "running"},
					{Name: memberName(1), Model: "demo", Window: 8000, State: "waiting"},
				},
				Boundaries: make([]boundary, 2),
			}}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			run := &reviewRun{
				task: 1, live: live, ctx: ctx, limit: 2, window: 8000,
				policy:   contextPolicy{Trigger: "threshold", First: "server", Keep: 1, TrimPercent: 10, TrimInterval: 5},
				meter:    &meter{limit: 50000, cancel: cancel, last: map[uint64]int64{}, save: func(int64) error { return nil }},
				sessions: []conversation{{}, {focus: "检查登录逻辑"}},
			}
			run.model = llm.NewOpenAIClient(config.OpenAIConfig{
				BaseURL: backend.URL, Model: "demo", APIKey: "fixture",
				APIInterface: protocol, Stream: false, TimeoutSeconds: 3,
			})
			run.chat = protocol == "chat"

			done, err := a.turn(run, 1, memberName(1), "源码片段", false, 1)
			if err != nil || !done {
				t.Fatalf("child text-only answer should end the child: done=%v err=%v", done, err)
			}
			if protocol == "responses" && toolChoice != "auto" {
				t.Fatalf("child must use tool_choice=auto, got %q", toolChoice)
			}
			if got := live.doc.Members[1].LastResult; got != "复核完成：未发现额外漏洞" {
				t.Fatalf("child final answer not preserved as result: %q", got)
			}
			if len(run.sessions[1].history) == 0 || run.sessions[1].history[len(run.sessions[1].history)-1].Content != "复核完成：未发现额外漏洞" {
				t.Fatalf("child final answer missing from history: %+v", run.sessions[1].history)
			}
			if live.doc.Members[1].State != "waiting" && live.doc.Members[1].State != "running" && live.doc.Members[1].State != "completed" {
				t.Fatalf("unexpected child state %q", live.doc.Members[1].State)
			}
		})
	}
}
