package desk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

func hasTool(defs []llm.ToolDefinition, name string) bool {
	for _, d := range defs {
		if d.Name == name {
			return true
		}
	}
	return false
}

func TestReviewToolDefsGitConditional(t *testing.T) {
	plain := reviewToolDefs(0, nil, false)
	if hasTool(plain, "git_inspect") || plain[len(plain)-1].Name != "learn_skill" {
		t.Fatal("git tool must be omitted when unavailable")
	}
	if !hasTool(plain, "list_files") || !hasTool(plain, "search_content") {
		t.Fatal("native file tools must always be advertised")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{{Name: "list_files", CallID: "l", Arguments: `{"pattern":"*.go"}`}, {Name: "search_content", CallID: "s", Arguments: `{"query":"token","include":"*.go"}`}}, true, nil); !ok {
		t.Fatal("valid file tool calls rejected")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{{Name: "search_content", CallID: "s", Arguments: `{"query":""}`}}, true, nil); ok {
		t.Fatal("invalid search_content accepted")
	}
	withGit := reviewToolDefs(0, nil, true)
	if !hasTool(withGit, "git_inspect") || withGit[len(withGit)-1].Name != "learn_skill" {
		t.Fatal("git tool must be enabled before learn_skill")
	}
	child := reviewToolDefs(1, nil, true)
	if !hasTool(child, "git_inspect") || hasTool(child, "learn_skill") {
		t.Fatal("child agent must receive git_inspect and no learn_skill")
	}
	if _, err := wire.DecodeTool("git_inspect", `{"action":"log","limit":5}`); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.DecodeTool("git_inspect", `{"action":"push"}`); err == nil {
		t.Fatal("write/unknown action must be rejected")
	}
	r := &reviewRun{live: &liveSession{doc: sessionDoc{Members: []memberView{{}}, Boundaries: make([]boundary, 1)}}, sessions: make([]conversation, 1)}
	if _, err := r.startSession(wire.Submission{Total: 1, Git: true}); err != nil || !r.live.doc.Git {
		t.Fatalf("startSession must persist git capability: %v %v", r.live.doc.Git, err)
	}
}

func TestPrimarySelfStopIsNudgedToContinueAuditing(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'demo','alias','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),1,1,50000);`); err != nil {
		t.Fatal(err)
	}
	var toolsSeen []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body row
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["tools"] != nil {
			for _, raw := range body["tools"].([]any) {
				if m, ok := raw.(map[string]any); ok {
					if name, _ := m["name"].(string); name != "" {
						toolsSeen = append(toolsSeen, name)
					}
				}
			}
		}
		io.WriteString(w, `{"id":"resp_primary","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"本轮我已完成所有工作，停止审计。"}]}]}`)
	}))
	defer backend.Close()
	live := &liveSession{doc: sessionDoc{
		Version: sessionVersion, RemoteVersion: 1, Git: true, Task: 1, Project: 1, Model: "demo", Window: 8000, State: "running",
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
	for i := 0; i < 4; i++ {
		done, err := a.turn(run, 0, memberName(0), "源码清单", false, 1)
		if err != nil || done {
			t.Fatalf("turn %d: done=%v err=%v", i, done, err)
		}
		history := run.sessions[0].history
		if len(history) == 0 || history[len(history)-1].Content != continueAuditPrompt {
			t.Fatalf("turn %d missing stern continuation prompt: %+v", i, history[len(history)-1])
		}
		if run.sessions[0].invalidTurns != 0 {
			t.Fatalf("turn %d incremented invalid protocol count for self-stop", i)
		}
		if i == 0 {
			if !strings.Contains(history[0].Content, "git_inspect") {
				t.Fatal("system prompt did not advertise git_inspect")
			}
			if len(toolsSeen) == 0 || !slicesContains(toolsSeen, "git_inspect") {
				t.Fatalf("request tools missing git_inspect: %v", toolsSeen)
			}
		}
		run.sessions[0].round++
	}
}

func slicesContains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
