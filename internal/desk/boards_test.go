package desk

import "testing"

func TestForumBoardsAndAgentLifecycle(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	activeTeam(t, a)
	board := request(t, a, "projects/1/boards", row{"name": "研发交流"}, 200)["id"]
	request(t, a, "projects/1/boards", row{"name": "研发交流"}, 400)
	topic := row{"board_id": board, "title": "测试", "body": "# 标题\n\n**正文**"}
	request(t, a, "projects/2/posts", topic, 400)
	post := request(t, a, "projects/1/posts", topic, 200)["id"]
	request(t, a, "projects/2/topic", row{"post_id": post, "locked": true}, 400)
	request(t, a, "projects/1/topic", row{"post_id": post, "locked": true}, 200)
	request(t, a, "projects/1/posts", row{"parent": post, "body": "locked"}, 400)
	request(t, a, "projects/1/topic", row{"post_id": post, "board_id": 0}, 200)
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	data := request(t, a, "projects/1/posts?board=0", nil, 200)
	if data["total"] != float64(1) || data["posts"].([]any)[0].(row)["locked"] != float64(1) {
		t.Fatal(data)
	}
	if request(t, a, "projects/1/posts?board=1", nil, 200)["total"] != float64(0) {
		t.Fatal("topic did not move")
	}
	request(t, a, "projects/1/topic", row{"post_id": post, "locked": false}, 200)
	request(t, a, "projects/1/posts", row{"parent": post, "body": "**回复**"}, 200)
	for _, state := range []string{"cancelled", "paused", "budget", "queued", "failed", "interrupted"} {
		if _, err := a.db.Exec(`UPDATE tasks SET state=? WHERE id=1`, state); err != nil {
			t.Fatal(err)
		}
		for _, entry := range request(t, a, "projects/1/posts", nil, 200)["members"].([]any) {
			m := entry.(row)
			if m["task_id"] == float64(1) && m["name"] == memberName(0) && m["presence"] != state {
				t.Fatal(state, m)
			}
		}
		request(t, a, "projects/1/posts", row{"parent": post, "body": "@主 Agent#1"}, 400)
	}
}
