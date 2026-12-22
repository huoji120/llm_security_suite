package desk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/repository"
	"code-review-agent/internal/reviewclient"
)

func workspace(t *testing.T, root string) *App {
	t.Helper()
	a, err := Open(context.Background(), root, "只读审查")
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func signedInHandler(a *App) http.Handler {
	auth := &WebAuth{sessions: make(map[string]time.Time)}
	id := token()
	auth.sessions[id] = time.Now().Add(time.Hour)
	handler := a.Handler(os.DirFS("."), auth)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: auth.cookieName(), Value: id})
		handler.ServeHTTP(w, r)
	})
}

func request(t *testing.T, a *App, path string, v any, status int) row {
	t.Helper()
	return requestWithKey(t, a, path, "", v, status)
}
func requestWithKey(t *testing.T, a *App, path, key string, v any, status int) row {
	t.Helper()
	method := "POST"
	if v == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:7420/api/"+path, strings.NewReader(encode(v)))
	r.RemoteAddr = "127.0.0.1:50000"
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	signedInHandler(a).ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	var data row
	_ = json.Unmarshal(w.Body.Bytes(), &data)
	return data
}
func TestLocalDeskOriginBoundary(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	handler := signedInHandler(a)
	for _, tc := range []struct {
		host, peer, origin, site string
		status                   int
	}{
		{"localhost:7420", "127.0.0.1:50000", "http://localhost:7420", "same-origin", 200},
		{"127.0.0.1:7420", "127.0.0.1:50000", "http://127.0.0.1:7420", "same-origin", 200},
		{"127.0.0.1:7420", "127.0.0.1:50000", "http://127.0.0.1:8080", "", 403},
		{"example.org", "127.0.0.1:50000", "http://example.org", "same-origin", 403},
		{"localhost:7420", "127.0.0.1:50000", "", "cross-site", 403},
		{"localhost:7420", "192.0.2.1:50000", "", "", 403},
	} {
		req := httptest.NewRequest("POST", "http://"+tc.host+"/api/client-groups", strings.NewReader(encode(row{"name": tc.host})))
		req.RemoteAddr = tc.peer
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Sec-Fetch-Site", tc.site)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.status {
			t.Fatalf("%+v: %d", tc, res.Code)
		}
	}
}
func TestPersistenceAndKnowledgeBoundary(t *testing.T) {
	root := t.TempDir()
	a := workspace(t, root)
	request(t, a, "state", nil, 200)
	request(t, a, "prompts", row{"base": 1, "body": "使用项目术语"}, 200)
	request(t, a, "prompts", row{"base": 1, "body": "覆盖并发编辑"}, 400)
	request(t, a, "knowledge", row{"kind": "memory", "title": "分页约定", "body": "订单查询使用 orderCursor"}, 200)
	request(t, a, "knowledge", row{"kind": "skill", "title": "分页测试", "body": "验证空列表和最后一页"}, 200)
	a.Close()
	a = workspace(t, root)
	defer a.Close()
	requestWithKey(t, a, "state", "stale-before-restart", nil, 200)
	var body string
	if err := a.db.QueryRow(`SELECT body FROM prompts ORDER BY id DESC LIMIT 1`).Scan(&body); err != nil || body != "使用项目术语" {
		t.Fatal(body, err)
	}
	for _, tc := range []struct{ kind, q string }{{"skill", "分页"}, {"memory", "OrderCursor"}} {
		hits, err := a.rank(tc.kind, tc.q, 3)
		if err != nil || len(hits) != 1 || hits[0]["kind"] != tc.kind {
			t.Fatalf("rank: %v %v", hits, err)
		}
	}
	request(t, a, "knowledge/1", row{"state": "archived"}, 200)
	if hits, err := a.rank("memory", "分页", 3); err != nil || len(hits) > 0 {
		t.Fatal(hits, err)
	}
}
func TestRejectWholeBatch(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	ctx := context.Background()
	post := llm.FunctionCall{Name: "post_forum", CallID: "one", Arguments: `{"title":"topic","body":"details"}`}
	submit := post
	submit.Name = "submit_review"
	submit.CallID = "end"
	for _, calls := range [][]llm.FunctionCall{{post, post}, {post, {Name: "unknown", CallID: "two", Arguments: "{}"}}, {post, {Name: "read_forum", CallID: "two", Arguments: `{"bad":1}`}}, {submit, post}, {post, {Name: "learn_skill", CallID: "two", Arguments: post.Arguments}}} {
		h, done, err := a.batch(ctx, 1, "tester", nil, calls, false, nil, forumDelivery{})
		if !errors.Is(err, llm.ErrToolProtocol) || done || len(h) > 0 {
			t.Fatal(h, done, err)
		}
	}
}
func gitFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	git := func(input string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(input)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	git("", "init", "--bare")
	git("commit refs/heads/main\ncommitter Test <test@example.org> 1700000000 +0000\ndata 4\ninit\nM 100644 inline main.go\ndata 13\npackage main\n\n\ndone\n", "fast-import", "--quiet")
	return dir, git("", "rev-parse", "refs/heads/main")
}

// End a continuous fixture only after the next model request proves that
// the report was committed without retiring the primary.
func pauseAfterReport(t *testing.T, a *App) {
	t.Helper()
	var id int64
	if err := a.db.QueryRow(`SELECT id FROM tasks WHERE state='running'`).Scan(&id); err != nil {
		t.Error(err)
		return
	}
	req := httptest.NewRequest("POST", "/", nil)
	req.SetPathValue("id", fmt.Sprint(id))
	if _, err := a.pauseJob(req); err != nil {
		t.Error(err)
	}
}

func TestTaskLifecycle(t *testing.T) {
	dir, sha := gitFixture(t)
	if !repository.Valid("https://github.com/example/project.git", "main") || !repository.Valid("https://git.internal:8443/team/x.git", "feature/one") || repository.Valid("https://secret@git.internal/test.git", "main") || repository.Valid(dir, "--help") {
		t.Fatal("project validation")
	}
	a := workspace(t, t.TempDir())
	defer a.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var payload row
		_ = json.Unmarshal(b, &payload)
		if payload["parallel_tool_calls"] != true || !strings.Contains(string(b), "使用项目术语") {
			t.Error("missing batch enablement or pinned prompt")
		}
		isChat := r.URL.Path == "/chat/completions"
		stream := payload["stream"] == true
		calls := []string{"post_forum", "read_forum"}
		if strings.Contains(string(b), "summary-0") {
			pauseAfterReport(t, a)
			return
		} else if strings.Contains(string(b), `"finish"`) {
			if !strings.Contains(string(b), "阶段报告已保存") {
				t.Error("missing report receipt")
			}
			calls = []string{"learn_skill", "remember", "submit_review"}
		} else if strings.Contains(string(b), "call-0") {
			if !strings.Contains(string(b), "call-1") || !strings.Contains(string(b), "topic") || isChat && strings.Count(string(b), `"tool_call_id"`) != 2 || !isChat && strings.Count(string(b), `"function_call_output"`) != 2 {
				t.Error("lost native call/output pairs")
			}
			calls = []string{"submit_review"}
		}
		var items []row
		for i, name := range calls {
			args := `{"title":"topic","body":"分页检查"}`
			if name == "read_forum" {
				args = "{}"
			}
			cid := fmt.Sprintf("call-%d", i)
			if len(calls) == 1 {
				cid = "finish"
			}
			if len(calls) == 3 {
				cid = fmt.Sprintf("summary-%d", i)
			}
			if isChat {
				items = append(items, row{"index": i, "id": cid, "type": "function", "function": row{"name": name, "arguments": args}})
			} else {
				items = append(items, row{"type": "function_call", "call_id": cid, "name": name, "arguments": args})
			}
		}
		usage := row{"total_tokens": 100}
		if isChat {
			msg := "message"
			if stream {
				msg = "delta"
			}
			v := encode(row{"choices": []row{{"index": 0, msg: row{"tool_calls": items}, "finish_reason": "tool_calls"}}, "usage": usage})
			if stream {
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", v)
			} else {
				fmt.Fprint(w, v)
			}
		} else {
			v := row{"status": "completed", "output": items, "usage": usage}
			if stream {
				fmt.Fprintf(w, "data: %s\n\n", encode(row{"type": "response.completed", "response": v}))
			} else {
				fmt.Fprint(w, encode(v))
			}
		}
	}))
	defer model.Close()
	post := func(path string, v any) row { return request(t, a, path, v, 200) }
	srv := httptest.NewServer(a.WorkerHandler())
	defer srv.Close()
	post("clients", row{"password": "test-secret", "group": "local"})
	c, err := reviewclient.New(reviewclient.Config{Server: srv.URL, Password: "test-secret", Name: "test"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cycle := func() {
		t.Helper()
		if err := c.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	cycle()
	post("projects", row{"name": "demo", "source": dir, "branch": "main", "source_type": "git", "client_id": 1})
	post("prompts", row{"base": 1, "body": "使用项目术语"})
	wait := func(tid int, state string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		tick := time.NewTicker(15 * time.Millisecond)
		defer tick.Stop()
		for {
			var got, detail string
			if err := a.db.QueryRow("SELECT state,detail FROM tasks WHERE id=?", tid).Scan(&got, &detail); err != nil {
				t.Fatal(err)
			}
			if got == state {
				return
			}
			if got != "running" && got != "queued" {
				t.Fatalf("job %d: %s %s", tid, got, detail)
			}
			select {
			case <-ctx.Done():
				t.Fatal("job timed out")
			case <-tick.C:
			}
		}
	}
	for i := range 4 {
		protocol := "responses"
		if i%2 == 1 {
			protocol = "chat"
		}
		post("models", row{"name": fmt.Sprint(i), "model": "test", "endpoint": model.URL, "protocol": protocol, "effort": "high", "key": "temporary", "stream": i >= 2})
		post("projects/1/agents", row{"model_id": i + 1, "agents": 2, "agent_models": []int{i + 1}})
		// Cover each combination of enabled/disabled time and token caps.
		post("tasks", row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": i % 2, "tokens": (i / 2) * 100000, "infinite": true})
		_ = c.Cycle(context.Background())
		wait(i+1, "paused")
		var used, n int
		if err := a.db.QueryRow(`SELECT used,(SELECT count(*) FROM calls WHERE task_id=t.id) FROM tasks t WHERE id=?`, i+1).Scan(&used, &n); err != nil || n != 6 {
			t.Fatal(used, n, err)
		}
		// The fourth request is already in flight when manually paused.
		checkpoint, e := a.readCheckpoint(int64(i + 1))
		if e != nil {
			t.Fatal(e)
		}
		view := checkpoint.Members[0]
		if view.Requests != 3 || !view.ContextEstimated || view.Context <= 0 || int64(used) != 300+view.Context {
			t.Fatal(used, view)
		}
	}
	if hits, err := a.rank("skill", "分页", 3); err != nil || len(hits) != 1 || hits[0]["state"] != "active" {
		t.Fatal("skill should be active without review", hits, err)
	}
	post("projects/1/posts", row{"parent": 1, "body": "confirmed"})
	post("projects/1/posts", row{"task_id": 2, "parent": 1, "body": "same project"})
	request(t, a, "projects/2/posts", row{"parent": 1, "body": "wrong project"}, 400)
	for _, bad := range []row{{"minutes": -1, "tokens": 0}, {"minutes": 0, "tokens": -1}, {"minutes": 0}, {"minutes": nil, "tokens": 0}, {"minutes": 1441, "tokens": 0}, {"minutes": 0, "tokens": 1000000001}} {
		request(t, a, "projects/1/automation", bad, 400)
	}
	post("projects/1/automation", row{"minutes": 0, "tokens": 0, "interval": 60, "infinite": true})
	var projectCalls int
	if err := a.db.QueryRow(`SELECT calls_limit FROM projects WHERE id=1`).Scan(&projectCalls); err != nil || projectCalls != 10000 {
		t.Fatalf("automation default calls limit=%d err=%v", projectCalls, err)
	}
	post("projects/1/automation", row{"minutes": 0, "tokens": 0, "calls": 1234, "interval": 60, "infinite": true})
	if err := a.db.QueryRow(`SELECT calls_limit FROM projects WHERE id=1`).Scan(&projectCalls); err != nil || projectCalls != 1234 {
		t.Fatalf("automation calls limit=%d err=%v", projectCalls, err)
	}
	ci := post("projects/1/key", row{})["key"].(string)
	request(t, a, "ci/1", row{"sha": sha}, 401)
	requestWithKey(t, a, "ci/1", "invalid-project-key", row{"sha": sha}, 401)
	requestWithKey(t, a, "ci/1", ci, row{"sha": sha}, 200)
	_ = c.Cycle(context.Background())
	wait(5, "paused")
	var unlimited bool
	if err := a.db.QueryRow(`SELECT minutes=0 AND tokens=0 AND used>0 FROM tasks WHERE id=5`).Scan(&unlimited); err != nil || !unlimited {
		t.Fatal("CI did not inherit unlimited budget or usage", err)
	}
	var ciCalls int
	if err := a.db.QueryRow(`SELECT calls_limit FROM tasks WHERE id=5`).Scan(&ciCalls); err != nil || ciCalls != 1234 {
		t.Fatalf("CI did not inherit calls budget=%d err=%v", ciCalls, err)
	}
	cycle()
	if same := requestWithKey(t, a, "ci/1", ci, row{"sha": sha}, 200); same["id"] != float64(5) {
		t.Fatal(same)
	}
	post("tasks", row{"module": "review", "kind": "commit", "sha": sha, "project_id": 1, "minutes": 0, "tokens": 1})
	_ = c.Cycle(context.Background())
	wait(6, "budget")
	for _, tc := range []struct {
		body row
		want int
	}{
		{row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 0, "tokens": 0}, 1234},
		{row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 0, "tokens": 0, "calls": 2}, 2},
	} {
		tid := int(post("tasks", tc.body)["id"].(float64))
		var callsLimit, callsUsed int
		if err := a.db.QueryRow(`SELECT calls_limit,calls_used FROM tasks WHERE id=?`, tid).Scan(&callsLimit, &callsUsed); err != nil || callsLimit != tc.want || callsUsed != 0 {
			t.Fatalf("calls budget task %d: limit=%d used=%d err=%v", tid, callsLimit, callsUsed, err)
		}
	}
	report := row{"findings": []row{{"title": "known issue", "severity": "high", "path": "main.go"}}}
	for _, n := range []float64{1, 0} {
		if post("projects/1/findings", report)["count"] != n {
			t.Fatal("project import dedup")
		}
	}
	post("findings/1", row{"state": "fixed"})
}
