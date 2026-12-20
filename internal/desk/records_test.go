package desk

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
)

func TestDeleteRecordsScopedAndAtomic(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	exec := func(sql string) {
		t.Helper()
		if _, err := a.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO posts(id,project_id,task_id,parent,author,title,body) VALUES(1,1,3,NULL,'A','report','a'),(2,1,NULL,1,'我','','human reply'),(3,1,NULL,NULL,'我','unrelated','stay'),(4,1,3,3,'A','','reply'),(5,2,2,NULL,'B','other','stay');
 INSERT INTO forum_boards VALUES(1,1,'board'); INSERT INTO forum_topics VALUES(1,1,1);INSERT INTO forum_deletions(post_id,task_id,author) VALUES(4,3,'A');INSERT INTO forum_pins VALUES(1,'A');INSERT INTO forum_inbox VALUES(1,'主 Agent',1,0,1);
 INSERT INTO calls(task_id,author,call_id,tool) VALUES(3,'A','test','test');INSERT INTO remote_actions(task_id,author,call_id,digest,status) VALUES(3,'A','test','','done');INSERT INTO agent_turns(task_id,member,part,round) VALUES(3,0,1,1);INSERT INTO agent_messages(task_id,member,body) VALUES(3,0,'question');INSERT INTO knowledge(kind,title,body,source,state) VALUES('memory','shared','keep',3,'active');INSERT INTO recommendations VALUES(3,1);UPDATE tasks SET session_hash='test',history_bytes=3 WHERE id=3`)
	paths := []string{filepath.Join(a.sessionDir, sessionName(3)), filepath.Join(a.sessionDir, historyName(3))}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertCount := func(q string, want int) {
		t.Helper()
		var got int
		if err := a.db.QueryRow(`SELECT count(*) FROM ` + q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s got %d want %d err %v", q, got, want, err)
		}
	}
	request(t, a, "tasks/delete", row{"ids": []int{3}}, 400)
	for _, ids := range [][]int{{3, 1}, {3, 3}, {3, 99}} {
		request(t, a, "tasks/delete", row{"ids": ids, "confirm": true}, 400)
	}
	request(t, a, "projects/delete", row{"ids": []int{1}, "confirm": true}, 400)
	assertCount("tasks", 3)
	assertCount("posts", 5)
	if got := encode(request(t, a, "tasks/deletable?project=1", nil, 200)["ids"]); got != "[3]" {
		t.Fatal(got)
	}
	exec(`CREATE TRIGGER stop_delete BEFORE DELETE ON tasks BEGIN SELECT RAISE(ABORT,'blocked');END`)
	request(t, a, "tasks/delete", row{"ids": []int{3}, "confirm": true}, 400)
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DROP TRIGGER stop_delete`)
	request(t, a, "tasks/delete", row{"ids": []int{3}, "confirm": true}, 200)
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("leftover", p)
		}
	}
	for _, table := range []string{"calls", "recommendations", "remote_actions", "agent_turns", "agent_messages", "forum_pins", "forum_inbox", "forum_topics", "forum_deletions"} {
		assertCount(table, 0)
	}
	assertCount("posts", 2)
	assertCount("posts where id in (3,5)", 2)
	assertCount("knowledge where source is null", 1)
	exec(`UPDATE tasks SET state='queued' WHERE id=1`)
	request(t, a, "projects/delete", row{"ids": []int{1}, "confirm": true}, 400)
	exec(`UPDATE tasks SET state='paused' WHERE id=1`)
	request(t, a, "projects/delete", row{"ids": []int{1}, "confirm": true}, 200)
	assertCount("projects", 1)
	assertCount("tasks where id=2", 1)
	assertCount("forum_boards", 0)
	assertCount("posts where id=5", 1)
	assertCount("pragma_foreign_key_check", 0)
	var id int
	if err := a.db.QueryRow(`SELECT ` + nextRecordID("tasks")).Scan(&id); err != nil || id != 4 {
		t.Fatal("reused task id", id, err)
	}
}
func TestVersionedToolDeletion(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	create := func(name string) any {
		return request(t, a, "python-tools", row{"name": name, "description": "测试", "code": "print(1)"}, 200)["id"]
	}
	a1, b := create("one"), create("two")
	items := []row{{"id": a1, "revision": 1}, {"id": b, "revision": 2}}
	request(t, a, "python-tools/delete", row{"items": items, "confirm": true}, 400)
	if len(request(t, a, "python-tools", nil, 200)["tools"].([]any)) != 2 {
		t.Fatal("partial delete")
	}
	items[1]["revision"] = 1
	request(t, a, "python-tools/delete", row{"items": items, "confirm": true}, 200)
	if id := create("three"); id.(float64) <= b.(float64) {
		t.Fatal("reused versioned handle", id)
	}
}
func TestAppendHistoryAcrossCompression(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	if _, err := a.db.Exec(`INSERT INTO agent_turns(id,task_id,member,part,round) VALUES(1,1,0,1,2)`); err != nil {
		t.Fatal(err)
	}
	before := []llm.Message{{Role: llm.RoleSystem, Content: "anchor"}, {Role: llm.RoleUser, Content: "request"}, {Role: llm.RoleAssistant, Content: "original evidence"}}
	r := &reviewRun{task: 1, sessions: []conversation{{history: before}}, live: &liveSession{doc: sessionDoc{Task: 1, Members: []memberView{{Name: memberName(0)}}, Boundaries: make([]boundary, 1)}}}
	if err := a.commitTurn(r, 0, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.sessionDir, historyName(1))
	prefix, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after := []llm.Message{before[0], before[1], {Role: llm.RoleUser, Name: "context_summary", Content: "condensed"}}
	if err = a.recordCompression(r, 0, 1, &contextCycle{original: before, changed: true, compression: "客户端总结"}, after, false); err != nil {
		t.Fatal(err)
	}
	r.sessions[0].history = append(after, llm.Message{Role: llm.RoleAssistant, Content: "continued"})
	if err = a.commitTurn(r, 0, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(b), string(prefix)) || strings.Count(string(b), "original evidence") != 1 || strings.Count(string(b), "anchor") != 1 {
		t.Fatal("rewrote prior history", err)
	}
	events := request(t, a, "tasks/1/history", nil, 200)["events"].([]any)
	if len(events) != 3 || events[1].(row)["type"] != "compaction" || !strings.Contains(encode(events[2]), "continued") {
		t.Fatal(events)
	}
	if !strings.Contains(encode(request(t, a, "tasks/1/conversation?member=0", nil, 200)), "客户端总结") {
		t.Fatal("missing marker")
	}
}
func TestMemberMemoryDirectActivation(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	for i, name := range []string{memberName(0), memberName(1)} {
		title := "团队约定" + name
		_, _, err := a.batch(context.Background(), 1, name, nil, []llm.FunctionCall{{Name: "remember", CallID: "note", Arguments: encode(row{"title": title, "body": "cursorPolicy" + name})}}, false, nil, forumDelivery{})
		if err != nil {
			t.Fatal(err)
		}
		hits, err := a.rank("memory", "cursorPolicy", 3)
		if err != nil || len(hits) != i+1 {
			t.Fatal(hits, err)
		}
	}
	listing := request(t, a, "memory", row{"action": "list", "path": "notes"}, 200)
	if !strings.Contains(encode(listing), "团队约定子 Agent 01") {
		t.Fatal(listing)
	}
	var doc []json.RawMessage
	if err := json.Unmarshal([]byte(encode(listing["items"])), &doc); err != nil || len(doc) != 2 {
		t.Fatal(err)
	}
}
