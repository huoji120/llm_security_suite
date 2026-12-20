package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
)

func activeTeam(t *testing.T, a *App) {
	t.Helper()
	_, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch) VALUES(1,'alpha','demo','main'),(2,'beta','demo','main');INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','test','demo','responses','high',0,'');
 INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state) VALUES(1,1,1,'review','snapshot','','manual',1,3,1,50000,'running'),(2,2,1,'review','snapshot','','manual',1,1,1,50000,'running'),(3,1,1,'review','snapshot','','manual',1,1,1,50000,'completed');
 INSERT INTO members(task_id,name,state) VALUES(1,'主 Agent','waiting'),(1,'子 Agent 01','running'),(1,'子 Agent 02','completed'),(2,'主 Agent','running'),(3,'主 Agent','completed')`)
	if err != nil {
		t.Fatal(err)
	}
}
func TestForumSubscriptionsAndMentions(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	counter := 0
	act := func(name, tool string, args row) string {
		t.Helper()
		counter++
		h, _, err := a.batch(context.Background(), 1, name, nil, []llm.FunctionCall{{Name: tool, CallID: fmt.Sprint(counter), Arguments: encode(args)}}, false, nil, forumDelivery{})
		if err != nil {
			t.Fatal(tool, err)
		}
		return h[1].Content
	}
	pending := func(tid int, name string, want int) {
		t.Helper()
		var n int
		if err := a.db.QueryRow(`SELECT count(*) FROM forum_inbox WHERE task_id=? AND name=?`, tid, name).Scan(&n); err != nil || n != want {
			t.Fatal(tid, name, n, want, err)
		}
	}
	main, sub := memberName(0), memberName(1)
	act(sub, "subscribe_forum", row{"subscribed": false})
	request(t, a, "projects/1/posts", row{"title": "title-only", "body": "body-only"}, 200)
	pending(1, main, 1)
	pending(1, sub, 0)
	pending(2, main, 0)
	act(main, "reply_forum", row{"post_id": 1, "body": "@子 Agent 01#1 需要确认"})
	pending(1, sub, 1)
	pending(1, main, 1)
	request(t, a, "projects/1/posts", row{"parent": 1, "body": "@全体成员 @all @全体"}, 200)
	pending(1, sub, 2)
	pending(1, main, 2)
	pending(1, memberName(2), 0)
	for _, bad := range []string{"@子 Agent 02#1", "@主 Agent#3", "@主 Agent#2"} {
		request(t, a, "projects/1/posts", row{"parent": 1, "body": bad}, 400)
	}
	act(sub, "subscribe_forum", row{"subscribed": true})
	act(sub, "pin_forum", row{"post_id": 1, "pinned": true})
	var d forumDelivery
	var s conversation
	if err := a.forumNotices(1, sub, &s, &d); err != nil || len(d.ids) != 2 || !strings.Contains(s.history[0].Content, "需要确认") {
		t.Fatal(err, d)
	}
	request(t, a, "projects/1/posts", row{"parent": 1, "body": "arrived during generation"}, 200)
	d.leaving = true
	d.canContinue = true
	h, done, err := a.batch(context.Background(), 1, sub, nil, []llm.FunctionCall{{Name: "submit_review", CallID: "closing", Arguments: `{"title":"done","body":"finished"}`}}, false, nil, d)
	if err != nil || done || !strings.Contains(h[1].Content, "submitted") {
		t.Fatal("lost late post", err)
	}
	pending(1, sub, 1)
	if !strings.Contains(act(sub, "read_forum_post", row{"post_id": 1}), "body-only") {
		t.Fatal("cannot read full post")
	}
	act(sub, "delete_forum", row{"post_id": 4})
	pending(1, sub, 0)
	for i := range 21 {
		act(main, "post_forum", row{"title": fmt.Sprintf("topic%02d", i), "body": "text shared"})
	}
	for _, tc := range []struct {
		scope, query string
		n            float64
	}{{"body", "title-only", 0}, {"title", "title-only", 1}, {"body", "需要确认", 1}, {"title", "需要确认", 0}, {"all", "topic", 21}} {
		v := request(t, a, "projects/1/posts?scope="+tc.scope+"&q="+tc.query, nil, 200)
		if v["total"] != tc.n {
			t.Fatal(tc, v["total"])
		}
	}
	for _, tool := range []string{"read_forum", "search_forum"} {
		var seen = map[float64]bool{}
		for page := 1; page <= 3; page++ {
			arg := row{"page": page}
			if tool == "search_forum" {
				arg["scope"] = "title"
				arg["query"] = "topic"
			}
			var v row
			if err := json.Unmarshal([]byte(act(main, tool, arg)), &v); err != nil {
				t.Fatal(err)
			}
			for _, p := range v["posts"].([]any) {
				id := p.(row)["id"].(float64)
				if seen[id] {
					t.Fatal("duplicate page")
				}
				seen[id] = true
			}
			if v["more"] != (page < 3) {
				t.Fatal("bad pagination", page)
			}
		}
		if tool == "search_forum" && len(seen) != 21 {
			t.Fatal(seen)
		}
	}
	request(t, a, "projects/1/posts/delete", row{"post_id": 1}, 200)
	if strings.Contains(encode(request(t, a, "projects/1/posts?q=title-only", nil, 200)), "body-only") {
		t.Fatal("deleted post visible")
	}
	if _, err := a.db.Exec(`UPDATE members SET state='completed' WHERE task_id=1 AND name='子 Agent 01'`); err != nil {
		t.Fatal(err)
	}
	pending(1, sub, 0)
	request(t, a, "projects/1/posts", row{"title": "wrong", "body": "@子 Agent 01#1"}, 400)
}
