package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

func TestProbeOnlyConfirmsInlineCompaction(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b row
		_ = json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/responses" || b["store"] != false || b["max_output_tokens"] != float64(16) || b["input"] != "Reply OK." {
			t.Error("wrong probe contract")
		}
		switch b["model"] {
		case "supported":
			json.NewEncoder(w).Encode(row{"status": "completed", "context_management": b["context_management"]})
		case "ignored":
			io.WriteString(w, `{"status":"completed"}`)
		case "denied":
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"param":"context_management","code":"unsupported_parameter"}}`)
		}
	}))
	defer server.Close()
	for name, want := range map[string]any{"supported": true, "ignored": nil, "denied": false} {
		v := request(t, a, "settings/context/probe", row{"model": name, "key": "fixture", "threshold": 2000, "endpoint": server.URL}, 200)
		if v["supported"] != want {
			t.Fatal(v)
		}
	}
	if m := modelInfo(row{"id": "m", "capabilities": row{"supports_server_side_compaction": true}}); m.Compaction == nil || !*m.Compaction {
		t.Fatal(m)
	}
	if m := modelInfo(row{"id": "m", "supports_remote_compaction": true}); m.Compaction != nil {
		t.Fatal("separate compact endpoint mistaken for inline compression")
	}
}
func TestInlineCompactionReplay(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, incremental := range []bool{false, true} {
			t.Run(fmt.Sprint(stream, incremental), func(t *testing.T) {
				a := workspace(t, t.TempDir())
				defer a.Close()
				if _, err := a.db.Exec(`INSERT INTO clients(id,name,pairing_key,password_hash,group_name,note) VALUES(1,'test','',x'','','');INSERT INTO projects(id,name,source,branch,client_id) VALUES(1,'demo','alias','main',1);INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','test','demo','responses','high',1,'');INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',1,1,1,50000)`); err != nil {
					t.Fatal(err)
				}
				calls := 0
				var anchors string
				backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					var req row
					json.NewDecoder(r.Body).Decode(&req)
					if !strings.Contains(encode(req["context_management"]), `"compact_threshold":2048`) {
						t.Error("missing threshold")
					}
					output := []row{{"type": "function_call", "call_id": "finish", "name": "submit_review", "arguments": `{"title":"ok","body":"done"}`}}
					if calls == 1 {
						anchors = encode(req["input"])
						output = []row{{"type": "compaction", "encrypted_content": "opaque/+/=="}, {"type": "configuration_update", "reasoning": row{"effort": "high"}}, {"type": "function_call", "call_id": "one", "name": "read_forum", "arguments": "{}"}}
					} else {
						items := req["input"].([]any)
						if req["previous_response_id"] != nil || len(items) != 6 || encode(items[:2]) != anchors || items[2].(row)["encrypted_content"] != "opaque/+/==" || items[3].(row)["type"] != "configuration_update" || items[4].(row)["call_id"] != "one" || items[5].(row)["type"] != "function_call_output" {
							t.Error("stateless replay", items)
						}
					}
					response := row{"id": "resp_demo", "status": "completed", "output": output}
					if stream {
						fmt.Fprintf(w, "data: %s\n\n", encode(row{"type": "response.completed", "response": response}))
					} else {
						json.NewEncoder(w).Encode(response)
					}
				}))
				defer backend.Close()
				live, err := a.newSession(wire.Assignment{Task: 1, Agents: 1}, 1, "demo", 8000, false)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				run := &reviewRun{task: 1, live: live, ctx: llm.WithCompaction(ctx, 2048), continuation: incremental, infinite: true, meter: &meter{limit: 50000, cancel: cancel, last: map[uint64]int64{}, save: func(int64) error { return nil }}, sessions: make([]conversation, 2), model: llm.NewOpenAIClient(config.OpenAIConfig{APIKey: "fixture", Model: "demo", BaseURL: backend.URL, Stream: stream, TimeoutSeconds: 3})}
				for range 2 {
					done, err := a.turn(run, 0, memberName(0), "sample", false, 1)
					if err != nil || done {
						t.Fatal(done, err)
					}
					run.sessions[0].round++
				}
				if live.doc.Members[0].Compactions != 1 {
					t.Fatal("compaction telemetry")
				}
			})
		}
	}
}
