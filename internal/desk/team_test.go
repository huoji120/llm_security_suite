package desk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestSpawnAuthorizationAtomic(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	spawn := func(id string, model int) llm.FunctionCall {
		return llm.FunctionCall{Name: "spawn_agent", CallID: id, Arguments: fmt.Sprintf(`{"model_id":%d,"focus":"review"}`, model)}
	}
	submit := llm.FunctionCall{Name: "submit_review", CallID: "end", Arguments: `{"title":"end","body":"review"}`}
	for _, tc := range []struct {
		child bool
		calls []llm.FunctionCall
	}{
		{true, []llm.FunctionCall{spawn("one", 2)}},
		{false, []llm.FunctionCall{spawn("one", 1)}},
		{false, []llm.FunctionCall{spawn("one", 2), spawn("two", 2)}},
		{false, []llm.FunctionCall{spawn("one", 2), submit}},
	} {
		plan := &spawnPlan{first: 1, remaining: 1, allowed: map[int64]agentModel{2: {id: 2}}}
		if tc.child {
			plan = nil
		}
		if _, _, err := a.batch(context.Background(), 1, "agent", nil, tc.calls, false, plan, forumDelivery{}); !errors.Is(err, llm.ErrToolProtocol) {
			t.Fatal("invalid delegation reached execution", err)
		}
	}
}
func TestProjectDynamicTeam(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	post := func(path string, v any) row { return request(t, a, path, v, 200) }
	var mainCalls, children atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b row
		_ = json.NewDecoder(r.Body).Decode(&b)
		tools := encode(b["tools"])
		input := encode(b["input"])
		call := func(id, name string, args row) row {
			return row{"type": "function_call", "call_id": id, "name": name, "arguments": encode(args)}
		}
		report := func(s string) row { return call("submit", "submit_review", row{"title": "section", "body": s}) }
		var out []row
		switch b["model"] {
		case "primary":
			n := mainCalls.Add(1)
			if (n == 1) != strings.Contains(tools, "spawn_agent") {
				t.Error("wrong primary tool availability", n)
			}
			switch n {
			case 1:
				out = []row{call("first", "spawn_agent", row{"model_id": 2, "focus": "first focus"}), call("second", "spawn_agent", row{"model_id": 3, "focus": "second focus"})}
			case 2:
				if !strings.Contains(input, "项目论坛新消息") || !strings.Contains(input, "report-left") || !strings.Contains(input, "report-right") {
					t.Error("missing automatic forum notifications")
				}
				out = []row{call("read", "read_forum", row{})}
			case 3:
				if !strings.Contains(input, "report-left") || !strings.Contains(input, "report-right") {
					t.Error("missing sibling reports")
				}
				out = []row{report("section complete")}
			case 4:
				if !strings.Contains(input, "汇总人") {
					t.Error("not primary synthesis")
				}
				out = []row{call("second-report", "submit_review", row{"title": "summary", "body": "another section"})}
			default:
				pauseAfterReport(t, a)
				return
			}
		case "left", "right":
			if strings.Contains(tools, "spawn_agent") || strings.Contains(tools, "learn_skill") || !strings.Contains(tools, "reply_forum") || !strings.Contains(input, "sample.go") {
				t.Error("child capability/scope")
			}
			if children.Add(1) <= 2 {
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return
			}
			out = []row{report("report-" + b["model"].(string))}
		default:
			t.Error("unexpected model")
		}
		json.NewEncoder(w).Encode(row{"status": "completed", "output": out, "usage": row{"input_tokens": 100, "output_tokens": 20}})
	}))
	defer backend.Close()
	defer close(release)
	worker := httptest.NewServer(a.WorkerHandler())
	defer worker.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte("package demo"), 0600); err != nil {
		t.Fatal(err)
	}
	post("clients", row{"password": "fixture-only"})
	client, err := reviewclient.New(reviewclient.Config{Server: worker.URL, Name: "test", Password: "fixture-only", Projects: []reviewclient.Project{{Source: wire.Source{Name: "demo", Type: "local"}, Path: dir}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cycle := func() error { return client.Cycle(context.Background()) }
	if err = cycle(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"primary", "left", "right"} {
		post("models", row{"name": name, "model": name, "endpoint": backend.URL, "protocol": "responses", "key": "demo-key"})
	}
	post("projects", row{"client_id": 1, "name": "demo", "source": "demo", "source_type": "local", "team": row{"model_id": 1, "agents": 3, "agent_models": []int{2, 3}}})
	for _, p := range []row{{"model_id": 1, "agents": 13}, {"model_id": 1, "agents": 3, "agent_models": []int{2, 2}}, {"model_id": 1, "agents": 2, "agent_models": []int{45}}, {"model_id": 1, "agents": 2}} {
		request(t, a, "projects/1/agents", p, 400)
	}
	post("tasks", row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 0, "tokens": 0, "infinite": true})
	post("projects/1/agents", row{"model_id": 3, "agents": 1})
	done := make(chan error, 1)
	go func() { done <- cycle() }()
	for range 2 {
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("premature exit", err)
		case <-time.After(5 * time.Second):
			t.Fatal("children did not start concurrently")
		}
	}
	path := "sessions/web/review-1.json"
	live := request(t, a, path, nil, 200)
	if len(live["members"].([]any)) != 3 || live["agent_limit"] != float64(3) || mainCalls.Load() != 1 {
		t.Fatal(live)
	}
	post("tasks/1/cancel", row{})
	<-done
	request(t, a, path+"/resume", row{"minutes": 0, "tokens": 1}, 400)
	post(path+"/resume", row{"minutes": 0, "tokens": 0})
	_ = cycle()
	doc := request(t, a, path, nil, 200)
	if doc["state"] != "paused" || doc["call_count"] != float64(7) || mainCalls.Load() != 5 || children.Load() != 4 {
		t.Fatal(doc, mainCalls.Load(), children.Load())
	}
	var n int
	var used int64
	if err := a.db.QueryRow(`SELECT count(*),(SELECT used FROM tasks WHERE id=1) FROM members WHERE state='completed' AND task_id=1`).Scan(&n, &used); err != nil || n != 2 || used < 720 {
		t.Fatal(n, used, err)
	}
}
