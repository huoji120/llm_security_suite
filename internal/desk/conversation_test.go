package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestPausePendingConversationAndUnlimitedRounds(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	source := t.TempDir()
	os.WriteFile(filepath.Join(source, "sample.go"), []byte("package test"), 0600)
	marker := filepath.Join(t.TempDir(), "execution-count")
	first := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b row
		json.NewDecoder(r.Body).Decode(&b)
		n := requests.Add(1)
		var calls []row
		call := func(id, name string, args row) row {
			return row{"id": id, "type": "function", "function": row{"name": name, "arguments": encode(args)}}
		}
		switch {
		case n == 1:
			close(first)
			<-release
			calls = []row{call("post", "post_forum", row{"title": "only once", "body": "evidence"}), call("python", "python", row{"code": fmt.Sprintf("from pathlib import Path\nimport time\np=Path(%q)\np.write_text(p.read_text()+'x' if p.exists() else 'x')\ntime.sleep(30)", marker)})}
		case n < 12:
			calls = []row{call(fmt.Sprint(n), "read_forum", row{})}
		case n == 12:
			if !strings.Contains(encode(b), "人工问题") {
				t.Error("missing user message")
			}
			calls = []row{call("answer", "reply_user", row{"message_id": 1, "body": "收到，按你的要求继续"}), call("section", "submit_review", row{"title": "section", "body": "complete"})}
		case n == 13:
			calls = []row{call("summary", "submit_review", row{"title": "summary", "body": strings.Repeat("长报告", 2000) + "尾部证据"})}
		default:
			pauseAfterReport(t, a)
			return
		}
		json.NewEncoder(w).Encode(row{"choices": []row{{"message": row{"content": "提供给用户的说明", "reasoning_content": "供应商返回的测试推理文本", "tool_calls": calls}, "finish_reason": "tool_calls"}}})
	}))
	defer backend.Close()
	worker := httptest.NewServer(a.WorkerHandler())
	defer worker.Close()
	request(t, a, "clients", row{"password": "fixture-chat"}, 200)
	request(t, a, "models", row{"name": "test", "model": "test", "protocol": "chat", "endpoint": backend.URL, "key": "fixture"}, 200)
	python, err := exec.LookPath("python")
	if err != nil {
		t.Fatal(err)
	}
	c, err := reviewclient.New(reviewclient.Config{Server: worker.URL, Name: "test", Password: "fixture-chat", Python: python, Projects: []reviewclient.Project{{Source: wire.Source{Name: "src", Type: "local"}, Path: source}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	request(t, a, "projects", row{"client_id": 1, "name": "test", "source_type": "local", "source": "src", "team": row{"model_id": 1, "agents": 1}}, 200)
	request(t, a, "tasks", row{"project_id": 1, "module": "review", "kind": "snapshot", "minutes": 0, "tokens": 0, "infinite": true}, 200)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- c.Cycle(ctx) }()
	select {
	case <-first:
	case <-time.After(4 * time.Second):
		t.Fatal("no first request")
	}
	request(t, a, "tasks/1/messages", row{"member": 0, "body": "人工问题：请继续检查"}, 200)
	close(release)
	wait := time.NewTicker(10 * time.Millisecond)
	defer wait.Stop()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
running:
	for {
		select {
		case <-deadline.C:
			t.Fatal("python did not begin")
		case <-wait.C:
			if _, e := os.Stat(marker); e == nil {
				break running
			}
		}
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(8 * time.Second):
		t.Fatal("client did not stop")
	}
	var state string
	a.db.QueryRow(`SELECT state FROM tasks WHERE id=1`).Scan(&state)
	if state != "paused" {
		t.Fatal(state)
	}
	history := request(t, a, "tasks/1/conversation?member=0", nil, 200)
	if !strings.Contains(encode(history), "供应商返回的测试推理文本") || !strings.Contains(encode(history), "only once") {
		t.Fatal("missing transcript")
	}
	checkpoint, err := a.readCheckpoint(1)
	if err != nil || checkpoint.Boundaries[0].Pending == nil {
		t.Fatal("missing pending batch", err)
	}
	request(t, a, "tasks/1/resume", row{"minutes": 0, "tokens": 0}, 200)
	_ = c.Cycle(context.Background())
	a.db.QueryRow(`SELECT state FROM tasks WHERE id=1`).Scan(&state)
	if state != "paused" || requests.Load() != 14 {
		t.Fatal(state, requests.Load())
	}
	b, err := os.ReadFile(marker)
	if err != nil || string(b) != "x" {
		t.Fatal("Python reexecuted", string(b), err)
	}
	var posts int
	a.db.QueryRow(`SELECT count(*) FROM posts WHERE title='only once'`).Scan(&posts)
	if posts != 1 {
		t.Fatal("post duplicated")
	}
	messages := request(t, a, "tasks/1/conversation?member=0", nil, 200)["messages"].([]any)
	if messages[0].(row)["state"] != "answered" {
		t.Fatal(messages)
	}
	request(t, a, "tasks/1/messages", row{"member": 0, "body": "paused"}, 200)
	latest := request(t, a, "tasks/1/reports", nil, 200)
	report := latest["report"].(row)
	if !strings.HasSuffix(report["body"].(string), "尾部证据") || latest["more"] != true || !strings.Contains(encode(request(t, a, "tasks/1/conversation?member=0", nil, 200)), "尾部证据") {
		t.Fatal("missing long report")
	}
	older := request(t, a, fmt.Sprintf("tasks/1/reports?before=%.0f", report["id"]), nil, 200)
	if older["more"] != false || older["report"].(row)["title"] != "section" {
		t.Fatal(older)
	}
}
func TestRestartPausesAndPreservesMessages(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	activeTeam(t, a)
	request(t, a, "clients", row{"password": "restart-fixture"}, 200)
	if _, err := a.db.Exec(`UPDATE tasks SET client_id=1;UPDATE tasks SET state='queued' WHERE id=2;INSERT INTO agent_messages(task_id,member,body) VALUES(1,0,'offline question');INSERT INTO agent_turns(task_id,member,part,round,reasoning) VALUES(1,0,1,19,'provider partial')`); err != nil {
		t.Fatal(err)
	}
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	var state string
	if err := a.db.QueryRow(`SELECT state FROM tasks WHERE id=1`).Scan(&state); err != nil || state != "paused" {
		t.Fatal(err, state)
	}
	if err := a.db.QueryRow(`SELECT state FROM tasks WHERE id=2`).Scan(&state); err != nil || state != "queued" {
		t.Fatal(err, state)
	}
	view := request(t, a, "tasks/1/conversation?member=0", nil, 200)
	if !strings.Contains(encode(view), "offline question") || !strings.Contains(encode(view), "interrupted") {
		t.Fatal("lost transcript or pending message")
	}
}
func TestUserCanMessageQueuedPrimary(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	if _, err := a.db.Exec(`DELETE FROM members WHERE task_id=2;UPDATE tasks SET state='queued' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	request(t, a, "tasks/2/messages", row{"member": 0, "body": "开工前请先看这条"}, 200)
	request(t, a, "tasks/2/messages", row{"member": 1, "body": "不存在的子成员"}, 400)
}
func TestSessionBulkDeleteAtomicAndLocked(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	defer a.Close()
	activeTeam(t, a)
	for i := 1; i <= 3; i++ {
		data := []byte(`{"version":3}`)
		if err := os.WriteFile(filepath.Join(a.sessionDir, sessionName(int64(i))), data, 0600); err != nil {
			t.Fatal(err)
		}
		a.db.Exec(`UPDATE tasks SET session_hash=? WHERE id=?`, digestBytes(data), i)
	}
	a.db.Exec(`UPDATE tasks SET state='paused' WHERE id=1`)
	request(t, a, "sessions/delete", row{"confirm": true, "items": []row{{"kind": "web", "file": "review-1.json"}, {"kind": "web", "file": "review-2.json"}}}, 400)
	if _, err := os.Stat(filepath.Join(a.sessionDir, "review-1.json")); err != nil {
		t.Fatal("partial deletion")
	}
	a.db.Exec(`UPDATE tasks SET state='queued' WHERE id=2`)
	request(t, a, "sessions/delete", row{"confirm": true, "items": []row{{"kind": "web", "file": "review-2.json"}}}, 400)
	request(t, a, "sessions/delete", row{"confirm": true, "items": []row{{"kind": "web", "file": "../outside.json"}}}, 400)
	request(t, a, "sessions/delete", row{"confirm": true, "items": []row{{"kind": "web", "file": "review-1.json"}, {"kind": "web", "file": "review-3.json"}}}, 200)
	for _, i := range []int{1, 3} {
		if _, err := os.Stat(filepath.Join(a.sessionDir, sessionName(int64(i)))); !os.IsNotExist(err) {
			t.Fatal("not deleted")
		}
	}
}
