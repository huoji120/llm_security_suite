package desk

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
)

func TestProjectForumMigrationAndScope(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "desk.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO projects(id,name,source,branch) VALUES(1,'one','a','main'),(2,'two','b','main');
 INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'model','test','demo','responses','high',1,'');
 INSERT INTO prompts(id,body,origin) VALUES(1,'demo','seed');
 INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',1,1,1,50000),(2,1,1,'review','snapshot','','manual',1,1,1,50000);
 CREATE TABLE posts(id INTEGER PRIMARY KEY,task_id INTEGER NOT NULL REFERENCES tasks,parent INTEGER REFERENCES posts,author TEXT NOT NULL,title TEXT NOT NULL,body TEXT NOT NULL,created INTEGER);
 CREATE INDEX discussion ON posts(task_id,id);
 CREATE TABLE forum_pins(post_id INTEGER PRIMARY KEY REFERENCES posts ON DELETE CASCADE,author TEXT NOT NULL);
 INSERT INTO posts VALUES(10,1,NULL,'Agent 01','first','legacy topic',100),(11,1,10,'我','','legacy reply',101),(12,2,NULL,'Agent 02','second','same project',102);
 INSERT INTO forum_pins VALUES(10,'我')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	a := workspace(t, dir)
	request(t, a, "projects/2/posts", row{"title": "other", "body": "private-other"}, 200)
	request(t, a, "projects/1/posts", row{"parent": 10, "task_id": 2, "body": "followup"}, 200)
	request(t, a, "projects/2/posts", row{"parent": 10, "body": "wrong-project"}, 400)
	request(t, a, "projects/2/posts", row{"task_id": 1, "title": "bad", "body": "wrong-source"}, 400)
	request(t, a, "projects/1/posts", row{"parent": 11, "body": "nested"}, 400)
	request(t, a, "projects/2/pin", row{"post_id": 10, "pinned": false}, 400)
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	first := request(t, a, "projects/1/posts", nil, 200)
	if first["total"] != float64(2) || !strings.Contains(encode(first), "same project") || strings.Contains(encode(first), "private-other") {
		t.Fatal(first)
	}
	matches := request(t, a, "projects/1/posts?q=FOLLOWUP", nil, 200)["posts"].([]any)
	if len(matches) != 3 || matches[0].(row)["pinned_by"] != "我" || matches[0].(row)["created"] != float64(100) || matches[1].(row)["parent"] != float64(10) || matches[2].(row)["task_id"] != float64(2) {
		t.Fatal(matches)
	}
	second := request(t, a, "projects/2/posts", nil, 200)
	if second["total"] != float64(1) || second["posts"].([]any)[0].(row)["task_id"] != nil || strings.Contains(encode(second), "legacy") {
		t.Fatal(second)
	}
	for name, args := range map[string]string{"reply_forum": `{"post_id":13,"body":"cross-project"}`, "pin_forum": `{"post_id":13,"pinned":true}`} {
		_, _, err := a.batch(context.Background(), 2, "Agent 01", nil, []llm.FunctionCall{{Name: name, CallID: "test", Arguments: args}}, false, nil, forumDelivery{})
		if !errors.Is(err, llm.ErrToolProtocol) {
			t.Fatal(name, err)
		}
	}
	for i := range 19 {
		request(t, a, "projects/1/posts", row{"title": fmt.Sprint(i), "body": "more"}, 200)
	}
	page := request(t, a, "projects/1/posts", nil, 200)
	last := request(t, a, "projects/1/posts?page=1", nil, 200)
	if page["more"] != true || last["more"] != false || !strings.Contains(encode(page), "legacy reply") || strings.Contains(encode(page), "same project") || !strings.Contains(encode(last), "same project") {
		t.Fatal("threads split or misordered")
	}
}
