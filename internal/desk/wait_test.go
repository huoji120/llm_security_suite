package desk

import (
	"context"
	"encoding/json"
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

func TestAsyncNamedChildAndWait(t *testing.T) {
	for _, gate := range []string{"wait", "submit_review"} {
		t.Run(gate, func(t *testing.T) {
			a := workspace(t, t.TempDir())
			defer a.Close()
			var mains, subs atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request row
				_ = json.NewDecoder(r.Body).Decode(&request)
				tool := "submit_review"
				args := row{"title": "report", "body": "final"}
				id := "child"
				if request["model"] == "child" {
					if strings.Contains(encode(request["tools"]), `"name":"wait"`) || !strings.Contains(encode(request["input"]), "小林") {
						t.Error("child role or nickname")
					}
					if subs.Add(1) == 1 {
						close(entered)
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					args["body"] = "child-finished"
				} else {
					switch mains.Add(1) {
					case 1:
						id = "spawn"
						tool = "spawn_agent"
						args = row{"name": "小林", "model_id": 2, "focus": "测试覆盖", "wait": false}
					case 2:
						select {
						case <-entered:
						case <-r.Context().Done():
							return
						}
						id = "join"
						tool = gate
						if gate == "wait" {
							args = row{}
						} else {
							args["body"] = "premature"
						}
					case 3:
						id = "after"
						if !strings.Contains(encode(request["input"]), "child-finished") {
							t.Error("missing child result")
						}
					case 4:
						id = "complete"
						args["body"] = "continued"
					default:
						pauseAfterReport(t, a)
						return
					}
				}
				json.NewEncoder(w).Encode(row{"status": "completed", "output": []row{{"type": "function_call", "call_id": id, "name": tool, "arguments": encode(args)}}})
			}))
			defer provider.Close()
			worker := httptest.NewServer(a.WorkerHandler())
			defer worker.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			request(t, a, "clients", row{"password": "fixture-team"}, 200)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "test.go"), []byte("package test"), 0600); err != nil {
				t.Fatal(err)
			}
			client, err := reviewclient.New(reviewclient.Config{Server: worker.URL, Name: "team", Password: "fixture-team", Projects: []reviewclient.Project{{Source: wire.Source{Name: "src", Type: "local"}, Path: dir}}}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Cycle(ctx); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"main", "child"} {
				request(t, a, "models", row{"endpoint": provider.URL, "protocol": "responses", "model": name, "name": name, "key": "fixture"}, 200)
			}
			request(t, a, "projects", row{"client_id": 1, "name": "test", "source": "src", "source_type": "local", "team": row{"agents": 2, "model_id": 1, "agent_models": []int{2}}}, 200)
			request(t, a, "tasks", row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 1, "tokens": 0, "infinite": true}, 200)
			finished := make(chan error, 1)
			go func() { finished <- client.Cycle(ctx) }()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
		waiting:
			for {
				select {
				case <-ctx.Done():
					t.Fatal("primary didn't run concurrently")
				case e := <-finished:
					t.Fatal("early exit", e)
				case <-tick.C:
					if mains.Load() < 2 {
						continue
					}
					data := request(t, a, "tasks/1", nil, 200)
					members := data["members"].([]any)
					if len(members) == 2 && members[0].(row)["state"] == "waiting" && members[1].(row)["state"] == "running" && members[1].(row)["nickname"] == "小林" {
						break waiting
					}
				}
			}
			close(release)
			<-finished
			if mains.Load() != 5 || subs.Load() != 1 {
				t.Fatal(mains.Load(), subs.Load())
			}
			var premature int
			if err := a.db.QueryRow(`SELECT count(*) FROM posts WHERE body='premature'`).Scan(&premature); err != nil || premature != 0 {
				t.Fatal("premature post committed")
			}
		})
	}
}
