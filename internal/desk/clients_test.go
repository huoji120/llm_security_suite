package desk

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestDreamReversibleAndKeyMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "desk.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE models(id INTEGER PRIMARY KEY,name TEXT UNIQUE,endpoint TEXT,model TEXT,protocol TEXT,effort TEXT,stream INTEGER,key_env TEXT);INSERT INTO models VALUES(1,'old','http://localhost','old','chat','high',0,'LEGACY_KEY')`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	a := workspace(t, dir)
	post := func(path string, v any) row { return request(t, a, path, v, 200) }
	post("models/1/key", row{"key": "replacement-value"})
	post("models", row{"name": "new", "model": "other", "endpoint": "https://model.test", "protocol": "chat", "effort": "low", "key": "created-value"})
	for _, body := range []string{"相同内容\n\nFirstItem", "相同内容\n\nNextItem", "相同内容\n\nLastItem"} {
		post("knowledge", row{"kind": "memory", "title": "测试规范", "body": body})
	}
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	var first, second string
	if err := a.db.QueryRow(`SELECT (SELECT api_key FROM models WHERE id=1),(SELECT api_key FROM models WHERE id=2)`).Scan(&first, &second); err != nil || first != "replacement-value" || second != "created-value" {
		t.Fatal("stored keys did not survive restart", err)
	}
	state := request(t, a, "state", nil, 200)
	if strings.Contains(encode(state), "-value") {
		t.Fatal("key in browser state")
	}
	hits, err := a.rank("memory", "FirstItem", 10)
	if err != nil || len(hits) != 1 || hits[0]["source_count"] != int64(3) || strings.Count(hits[0]["body"].(string), "相同内容") != 1 {
		t.Fatal(hits, err)
	}
	request(t, a, "knowledge/1", row{"state": "archived"}, 400)
	post("dream/3/undo", row{})
	hits, err = a.rank("memory", "测试规范", 10)
	if err != nil || len(hits) != 3 {
		t.Fatal(hits, err)
	}
	if v := post("dream", row{}); v["merged"] != float64(3) {
		t.Fatal(v)
	}
	if v := post("dream", row{}); v["merged"] != float64(0) {
		t.Fatal("repeated dream", v)
	}
}
func TestClientGroupsSurviveMoveAndRestart(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	for _, name := range []string{" ", "未分组", "全部分组", strings.Repeat("组", 41)} {
		request(t, a, "client-groups", row{"name": name}, 400)
	}
	request(t, a, "client-groups", row{"name": " 空组 "}, 200)
	request(t, a, "client-groups", row{"name": "空组"}, 400)
	request(t, a, "clients", row{"group": "旧组", "password": "fixture-only"}, 200)
	request(t, a, "clients/1", row{"group": "新组", "action": "edit"}, 200)
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	list := request(t, a, "client-groups", nil, 200)["groups"].([]any)
	got := map[string]bool{}
	for _, item := range list {
		got[item.(row)["name"].(string)] = true
	}
	for _, n := range []string{"未分组", "旧组", "新组", "空组"} {
		if !got[n] {
			t.Fatal("missing group", n)
		}
	}
	if len(list) != 4 {
		t.Fatal("duplicate groups")
	}
}
func TestWorkerOwnershipAndRevocation(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	ctx := context.Background()
	srv := httptest.NewServer(a.WorkerHandler())
	defer srv.Close()
	post := func(path string, v any) row { return request(t, a, path, v, 200) }
	dir := t.TempDir()
	for _, file := range []string{"index.go", ".private.go", "creds.env", "vendor/example.go"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("// "+file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	post("clients", row{"password": "test-secret", "group": "team1"})
	key := wire.Key("test-secret", a.workerSalt)
	src := wire.Source{Name: "app", Type: "local"}
	cfg := reviewclient.Config{Server: srv.URL, Password: "test-secret", Name: "workstation", Projects: []reviewclient.Project{{Source: src, Path: dir}}}
	client := func(cfg reviewclient.Config) *reviewclient.Client {
		t.Helper()
		c, err := reviewclient.New(cfg, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := client(cfg)
	binding := row{"client_id": 1, "name": "local", "source": "app", "source_type": "local"}
	request(t, a, "projects", binding, 400)
	wrong := cfg
	wrong.Password = "wrong-pass"
	if !errors.Is(client(wrong).Cycle(ctx), reviewclient.ErrRevoked) {
		t.Fatal("bad password accepted")
	}
	request(t, a, "clients", row{"password": cfg.Password}, 400)
	if err := c.Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	post("clients/1", row{"action": "edit", "group": "team2", "note": "CI runner"})
	post("projects", binding)
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM clients WHERE name='workstation' AND group_name='team2' AND note='CI runner' AND platform IN ('linux','darwin','windows')`).Scan(&count); err != nil || count != 1 {
		t.Fatal("identity", count, err)
	}
	replay, err := wire.Seal(key, wire.Submission{Event: "next", RemoteAPI: true, ConversationAPI: true, Name: "workstation", Catalog: []wire.Source{src}, Platform: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{200, 401} {
		req := httptest.NewRequest("POST", "/worker", bytes.NewReader(replay))
		req.Header.Set("X-Review-Client", wire.Tag(key))
		res := httptest.NewRecorder()
		a.WorkerHandler().ServeHTTP(res, req)
		if res.Code != want {
			t.Fatal("replay", res.Code)
		}
	}
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !bytes.Contains(b, []byte("index.go")) || bytes.Contains(b, []byte(".private.go")) || bytes.Contains(b, []byte("creds.env")) || bytes.Contains(b, []byte("vendor/example.go")) {
			t.Error("incorrect local file selection")
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer model.Close()
	defer close(release)
	post("models", row{"name": "local", "model": "demo", "endpoint": model.URL, "protocol": "chat", "effort": "high", "key": "temporary"})
	post("projects/1/agents", row{"model_id": 1, "agents": 1})
	job := row{"module": "review", "kind": "snapshot", "project_id": 1, "minutes": 1, "tokens": 20000}
	post("tasks", job)
	post("tasks", job)
	other := cfg
	other.Password = "another-fixture"
	post("clients", row{"password": other.Password})
	if err := client(other).Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = a.db.QueryRow(`SELECT state FROM tasks WHERE id=1`).Scan(&state); err != nil || state != "queued" {
		t.Fatal("cross-client claim", state, err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Cycle(ctx) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("no model request", err)
	case <-time.After(4 * time.Second):
		t.Fatal("client did not start")
	}
	post("clients/1", row{"action": "kick"})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("inflight model request not cancelled")
	}
	if err = a.db.QueryRow(`SELECT count(*) FROM tasks WHERE state='cancelled'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	if !errors.Is(c.Cycle(ctx), reviewclient.ErrRevoked) {
		t.Fatal("revoked client accepted")
	}
	request(t, a, "tasks", job, 400)
	post("clients/1", row{"action": "pair", "password": "new-password"})
	cfg.Password = "new-password"
	if err = client(cfg).Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	post("projects/1/posts", row{"task_id": 2, "title": "old", "body": "discussion"})
	post("projects", row{"name": "second", "source": "app", "branch": "", "source_type": "local", "client_id": 1})
	post("projects/2/posts", row{"title": "other", "body": "never visible"})
	call := func(i int, name, args string) llm.FunctionCall {
		return llm.FunctionCall{CallID: fmt.Sprint(i), Name: name, Arguments: args}
	}
	for i, who := range []string{"Agent 01", "Agent 02"} {
		calls := []llm.FunctionCall{call(1, "pin_forum", fmt.Sprintf(`{"post_id":1,"pinned":%t}`, i == 0)), call(2, "reply_forum", `{"post_id":1,"body":"带关键字的回复"}`), call(3, "search_forum", `{"query":"关键字"}`), call(4, "read_forum", `{}`)}
		h, _, e := a.batch(ctx, 1, who, nil, calls, false, nil, forumDelivery{})
		if e != nil || len(h) != 8 || !strings.Contains(h[6].Content, "关键字") || strings.Contains(h[7].Content, "never visible") || strings.Contains(h[7].Content, `"pinned_by":"Agent 01"`) != (i == 0) {
			t.Fatal(h, e)
		}
	}
	request(t, a, "projects/1/pin", row{"post_id": 2, "pinned": true}, 400)
}
