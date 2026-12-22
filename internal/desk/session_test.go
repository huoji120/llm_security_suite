package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestDiscoveryAndSettings(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	var redirected atomic.Bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer demo-key" {
			t.Error("wrong method or auth")
		}
		switch r.URL.EscapedPath() {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"org/name","context_length":32000,"top_provider":{"max_completion_tokens":2048}},{"id":"bare","max_model_len":"4096"},{"id":"bare"},{}]}`)
		case "/v1/models/org%2Fname":
			io.WriteString(w, `{"id":"org/name","temperature":0,"defaults":{"top_p":0.8},"capabilities":{"supports_previous_response_id":true}}`)
		case "/fail/models":
			http.Error(w, "demo-key", 401)
		case "/bad/models":
			io.WriteString(w, "<html>")
		case "/redirect/models":
			http.Redirect(w, r, "/leak", 302)
		case "/leak":
			redirected.Store(true)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	post := func(path string, v any) row { return request(t, a, path, v, 200) }
	for _, path := range []string{"/v1", "/v1/responses", "/v1/chat/completions/"} {
		list := post("models/discover", row{"endpoint": backend.URL + path, "key": "demo-key"})
		items := list["models"].([]any)
		if list["endpoint"] != backend.URL+"/v1" || len(items) != 2 || items[0].(row)["max_output_tokens"] != float64(2048) || items[1].(row)["max_output_tokens"] != nil || items[1].(row)["max_context_tokens"] != float64(4096) {
			t.Fatal(list)
		}
	}
	for _, path := range []string{"/bad", "/fail", "/redirect", "/missing"} {
		v := request(t, a, "models/discover", row{"endpoint": backend.URL + path, "key": "demo-key"}, 400)
		if strings.Contains(encode(v), "demo-key") || redirected.Load() {
			t.Fatal(v)
		}
	}
	post("models", row{"name": "a", "model": "org/name", "endpoint": backend.URL + "/v1/responses", "key": "demo-key", "protocol": "responses", "effort": "high"})
	detail := post("models/discover", row{"endpoint": "https://invalid.invalid/", "saved_id": 1, "model": "org/name"})["models"].([]any)[0].(row)
	if detail["temperature"] != float64(0) || detail["top_p"] != 0.8 || detail["continuation"] != true {
		t.Fatal(detail)
	}
	post("models/1/parameters", row{"max_output_tokens": 600, "max_context_tokens": 5000, "temperature": 0, "top_p": 0.8, "effort": "low", "continuation": true, "stream": true})
	request(t, a, "models/1/parameters", row{"max_output_tokens": 9000, "max_context_tokens": 2048, "effort": "low"}, 400)
	m := request(t, a, "state", nil, 200)["models"].([]any)[0].(row)
	if m["max_output_tokens"] != float64(600) || m["temperature"] != float64(0) || m["continuation"] != float64(1) || m["endpoint"] != backend.URL+"/v1" {
		t.Fatal(m)
	}
}

func TestReviewSessionContinuation(t *testing.T) {
	for _, mode := range []string{"responses", "sse", "off", "rejected", "missing-id", "rate-limit", "resume", "changed", "chat"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			a := workspace(t, root)
			defer a.Close()
			a.legacyDir = t.TempDir()
			post := func(p string, v any) row { return request(t, a, p, v, 200) }
			var requests atomic.Int32
			reached, release := make(chan struct{}), make(chan struct{})
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body row
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				n := requests.Add(1)
				chat := mode == "chat"
				last := int32(3)
				if mode == "rejected" || mode == "resume" || mode == "rate-limit" {
					last++
				}
				if n > last {
					pauseAfterReport(t, a)
					return
				}
				capKey := "max_output_tokens"
				if chat {
					capKey = "max_tokens"
				}
				if body[capKey] != float64(500) || body["temperature"] != float64(0) || body["top_p"] != 0.8 {
					t.Errorf("model params: %v %v %v", body[capKey], body["temperature"], body["top_p"])
				}
				previous := body["previous_response_id"]
				delta := n == 2 && mode != "off" && mode != "missing-id" && !chat || mode == "rate-limit" && n == 3
				if delta {
					input := body["input"].([]any)
					if previous != "resp_1" || len(input) != 2 || input[0].(row)["call_id"] != "post" || input[1].(row)["call_id"] != "read" || input[0].(row)["type"] != "function_call_output" {
						t.Errorf("invalid continuation %v %v", previous, input)
					}
				} else if n == last && (mode == "responses" || mode == "sse" || mode == "rate-limit" || mode == "resume") {
					if previous != fmt.Sprintf("resp_%d", n-1) || !strings.Contains(encode(body["input"]), "阶段报告已保存") {
						t.Errorf("missing continuation after report %v %v", mode, previous)
					}
				} else if previous != nil {
					t.Errorf("cross-scope ID: %v", previous)
				}
				if n == 3 && mode == "resume" {
					if len(body["input"].([]any)) != 7 || !strings.Contains(encode(body["input"]), "暂停时的补充") || !strings.Contains(encode(body["input"]), "call_id") {
						t.Error("resume lost forum notice or call history")
					}
				} else if n == 3 && mode == "rejected" || n == 2 && (mode == "off" || mode == "missing-id") {
					if len(body["input"].([]any)) != 6 {
						t.Error("missing full history")
					}
				}
				if n == 2 {
					switch mode {
					case "rejected":
						w.WriteHeader(400)
						io.WriteString(w, `{"error":{"message":"previous_response_id is not supported"}}`)
						return
					case "rate-limit":
						w.WriteHeader(429)
						io.WriteString(w, `{"error":{"message":"rate limited"}}`)
						return
					case "resume", "changed":
						close(reached)
						select {
						case <-release:
						case <-r.Context().Done():
						}
						return
					}
				}
				calls := []string{"submit_review"}
				if n == 1 {
					calls = []string{"post_forum", "read_forum"}
				}
				var output []row
				for _, tool := range calls {
					id := strings.Split(tool, "_")[0]
					if tool == "submit_review" {
						id += fmt.Sprint(n)
					}
					args := `{"title":"topic","body":"note"}`
					if tool == "read_forum" {
						args = "{}"
					}
					if chat {
						output = append(output, row{"id": id, "type": "function", "function": row{"name": tool, "arguments": args}})
					} else {
						output = append(output, row{"type": "function_call", "call_id": id, "name": tool, "arguments": args})
					}
				}
				if chat {
					json.NewEncoder(w).Encode(row{"choices": []row{{"message": row{"tool_calls": output}, "finish_reason": "tool_calls"}}, "usage": row{"prompt_tokens": 200, "completion_tokens": 20, "prompt_tokens_details": row{"cached_tokens": 50}}})
					return
				}
				id := fmt.Sprintf("resp_%d", n)
				if mode == "missing-id" {
					id = ""
				}
				response := row{"status": "completed", "id": id, "output": output, "usage": row{"input_tokens": 100 * n, "output_tokens": 10, "input_tokens_details": row{"cached_tokens": 50}}}
				if mode == "sse" {
					fmt.Fprintf(w, "data: %s\n\n", encode(row{"type": "response.completed", "response": response}))
				} else {
					json.NewEncoder(w).Encode(response)
				}
			}))
			defer model.Close()
			defer close(release)
			srv := httptest.NewServer(a.WorkerHandler())
			defer srv.Close()
			dir := t.TempDir()
			src := filepath.Join(dir, "main.go")
			if err := os.WriteFile(src, []byte("package main"), 0600); err != nil {
				t.Fatal(err)
			}
			post("clients", row{"password": "fixture-pass"})
			c, err := reviewclient.New(reviewclient.Config{Server: srv.URL, Password: "fixture-pass", Name: "desk", Projects: []reviewclient.Project{{Source: wire.Source{Name: "src", Type: "local"}, Path: dir}}}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cycle := func() error { return c.Cycle(context.Background()) }
			if err = cycle(); err != nil {
				t.Fatal(err)
			}
			if mode == "resume" || mode == "changed" {
				result := directoryTest(t, a, c, dir, 200)
				post("projects", row{"client_id": 1, "name": "test", "source": dir, "source_type": "local", "check_id": result["check_id"]})
			} else {
				post("projects", row{"client_id": 1, "name": "test", "source": "src", "source_type": "local"})
			}
			protocol := "responses"
			if mode == "chat" {
				protocol = "chat"
			}
			post("models", row{"model": "fixture", "name": "Fixture", "protocol": protocol, "endpoint": model.URL, "key": "secret-fixture", "effort": "high", "stream": mode == "sse", "continuation": mode != "off", "max_output_tokens": 500, "max_context_tokens": 32000, "temperature": 0, "top_p": 0.8})
			post("projects/1/agents", row{"model_id": 1, "agents": 1})
			post("tasks", row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 5, "tokens": 100000, "infinite": true})
			path := "sessions/web/review-1.json"
			// A data directory equal to the working directory must not list
			// native snapshots twice as legacy sessions.
			a.legacyDir = a.sessionDir
			if mode == "resume" || mode == "changed" {
				done := make(chan error, 1)
				go func() { done <- cycle() }()
				select {
				case <-reached:
				case err := <-done:
					t.Fatal(err)
				case <-time.After(4 * time.Second):
					t.Fatal("model was not reached")
				}
				live := request(t, a, path, nil, 200)
				if len(live["members"].([]any)) != 1 || live["members"].([]any)[0].(row)["state"] != "running" || strings.Contains(encode(live), "package main") {
					t.Fatal(live)
				}
				request(t, a, path+"/delete", row{"confirm": "review-1.json"}, 400)
				post("tasks/1/pause", row{})
				<-done
				if mode == "resume" {
					post("projects/1/posts", row{"title": "暂停时的补充", "body": "继续后接收"})
					roster := request(t, a, "projects/1/posts", nil, 200)["members"].([]any)
					if len(roster) != 1 || roster[0].(row)["subscribed"] != float64(1) || roster[0].(row)["pending"] != float64(1) || roster[0].(row)["handle"] != "@主 Agent#1" {
						t.Fatal("identity lost", roster)
					}
				}
				if mode == "changed" {
					if err = os.WriteFile(src, []byte("package other"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				post(path+"/resume", row{"minutes": 2, "tokens": 100000})
			}
			err = cycle()
			doc := request(t, a, path, nil, 200)
			rows, e := a.listSessions(nil)
			if e != nil || len(rows.([]row)) != 1 {
				t.Fatal("expected a single session", rows, e)
			}
			if mode == "rate-limit" && requests.Load() != 5 {
				t.Fatal("expected one retry of the same response chain", requests.Load())
			}
			if mode == "changed" {
				if err == nil || doc["state"] != "paused" || requests.Load() != 2 {
					t.Fatal(err, doc["state"], requests.Load())
				}
				return
			}
			if doc["state"] != "paused" || doc["call_count"] != float64(4) {
				t.Fatal(err, doc)
			}
			m := doc["members"].([]any)[0].(row)
			if mode == "responses" || mode == "sse" {
				if m["cached"] != float64(150) || m["cache_input"] != float64(600) || m["context_estimated"] != true || m["context"].(float64) <= 0 || m["tokens"] != 630+m["context"].(float64) || m["transport"] != "ID 续接" {
					t.Fatal(m)
				}
			}
			if mode == "chat" && (m["cached"] != float64(150) || m["cache_input"] != float64(600)) {
				t.Fatal(m)
			}
			var count int
			if e := a.db.QueryRow(`SELECT count(*) FROM posts WHERE author='主 Agent'`).Scan(&count); e != nil || count != 3 {
				t.Fatal("tool replay", count, e)
			}
			raw, e := os.ReadFile(filepath.Join(a.sessionDir, "review-1.json"))
			if e != nil || !json.Valid(raw) || strings.Contains(string(raw), "secret-fixture") {
				t.Fatal("invalid session", e)
			}
			post(path+"/delete", row{"confirm": "review-1.json"})
			if _, e = os.Stat(filepath.Join(a.sessionDir, historyName(1))); !os.IsNotExist(e) {
				t.Fatal("history survived session deletion", e)
			}
			if _, e = os.Stat(filepath.Join(a.sessionDir, "review-1.json")); !os.IsNotExist(e) {
				t.Fatal(e)
			}
		})
	}
}
func TestLegacySessions(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	a.legacyDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(a.legacyDir, "prior.1.json"), []byte(`{"version":2,"workspace":"demo","workers":[{"status":{"name":"Agent","turn":3},"messages":[{"type":"function_call","name":"review","arguments":"sensitive"}]}],"budget":{"used_tokens":230}}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := "sessions/legacy/prior.1.json"
	d := request(t, a, path, nil, 200)
	if d["legacy_tokens"] != float64(230) || d["call_count"] != float64(1) || strings.Contains(encode(d), "sensitive") {
		t.Fatal(d)
	}
	request(t, a, path+"/delete", row{"confirm": "other.json"}, 400)
	request(t, a, path+"/delete", row{"confirm": "prior.1.json"}, 200)
	request(t, a, path, nil, 400)
}
