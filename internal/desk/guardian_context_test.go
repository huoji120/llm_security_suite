package desk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
)

func guardianCall(id, name string, args row) llm.FunctionCall {
	return llm.FunctionCall{CallID: id, Name: name, Arguments: encode(args)}
}

func guardianCalls(t *testing.T, a *App, tid int64, name string, calls ...llm.FunctionCall) []row {
	t.Helper()
	history, _, err := a.batch(withGuardianContext(context.Background()), tid, name, nil, calls, false, nil, forumDelivery{})
	if err != nil {
		t.Fatalf("guardian batch %s: %v", name, err)
	}
	if len(history) != 2*len(calls) {
		t.Fatalf("guardian batch history = %d, want %d", len(history), 2*len(calls))
	}
	out := make([]row, len(calls))
	for i := range calls {
		if err := json.Unmarshal([]byte(history[len(calls)+i].Content), &out[i]); err != nil {
			t.Fatalf("guardian batch result %d: %v", i, err)
		}
	}
	return out
}

func guardianCallErr(a *App, tid int64, name string, c llm.FunctionCall) error {
	_, _, err := a.batch(withGuardianContext(context.Background()), tid, name, nil, []llm.FunctionCall{c}, false, nil, forumDelivery{})
	return err
}

func TestGuardianToolsAndPrompts(t *testing.T) {
	mainDefs := guardianToolDefs(0, nil)
	names := map[string]bool{}
	for _, d := range mainDefs {
		names[d.Name] = true
	}
	for _, want := range []string{
		"guardian_memory", "read_forum", "search_forum", "read_forum_post", "post_forum",
		"reply_forum", "pin_forum", "delete_forum", "report_asset", "report_endpoint", "report_finding", "request_approval",
	} {
		if !names[want] {
			t.Fatalf("main guardian tools missing %q", want)
		}
	}
	childNames := map[string]bool{}
	for _, d := range guardianToolDefs(1, nil) {
		childNames[d.Name] = true
	}
	for _, want := range []string{
		"guardian_memory", "read_forum", "search_forum", "read_forum_post", "post_forum",
		"reply_forum", "pin_forum", "delete_forum", "report_finding",
	} {
		if !childNames[want] {
			t.Fatalf("child guardian tools missing %q", want)
		}
	}
	if childNames["request_approval"] || childNames["spawn_agent"] {
		t.Fatal("child received main-only tools")
	}
	for _, prompt := range []string{guardianPolicy, guardianMainPrompt, guardianChildPrompt, continueGuardianPrompt} {
		if !strings.Contains(prompt, "guardian_memory") || !strings.Contains(prompt, "read_forum") {
			t.Fatalf("prompt missing memory/forum guidance: %q", prompt)
		}
	}
	mem := llm.FunctionCall{CallID: "v1", Name: "guardian_memory", Arguments: `{"action":"list"}`}
	if _, ok := validateBatch(nil, []llm.FunctionCall{mem}, true, nil); ok {
		t.Fatal("review task accepted guardian_memory")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{mem}, true, nil, true); !ok {
		t.Fatal("guardian task rejected guardian_memory")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{guardianCall("v2", "remember", row{"title": "x", "body": "y"})}, true, nil, true); ok {
		t.Fatal("guardian task accepted global remember")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{guardianCall("v3", "guardian_memory", row{"action": "list", "bogus": 1})}, true, nil, true); ok {
		t.Fatal("guardian_memory accepted unknown field")
	}
	if _, ok := validateBatch(nil, []llm.FunctionCall{guardianCall("v4", "read_forum", row{"page": 1})}, true, nil, true); !ok {
		t.Fatal("guardian task rejected read_forum")
	}
}

func TestGuardianMemoryAndForumTools(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'model','http://model.invalid','model','responses','high',0,'');
 INSERT INTO projects(id,name,source,branch,source_type) VALUES(1,'办公网','10.0.0.0/24','','network'),(2,'测试网','10.1.0.0/24','','network');
 INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state)
 SELECT id,id,1,'guardian','network','','manual',(SELECT max(id) FROM prompts WHERE scope='guardian'),2,30,100000,'running' FROM projects`); err != nil {
		t.Fatal(err)
	}

	// Memory: create, list/search/read/update, cross-task recall, isolation and delete.
	saved := guardianCalls(t, a, 1, "主 Agent", guardianCall("m1", "guardian_memory", row{
		"action": "save", "title": "网关约定", "body": "核心网段优先检查网关 10.0.0.1",
	}))
	memID := int64(saved[0]["id"].(float64))
	var source string
	if err := a.db.QueryRow(`SELECT source FROM guardian_memory WHERE id=? AND project_id=1`, memID).Scan(&source); err != nil || !strings.Contains(source, "主 Agent") {
		t.Fatalf("guardian memory source=%q err=%v", source, err)
	}
	var leaked int
	if err := a.db.QueryRow(`SELECT count(*) FROM knowledge WHERE kind='memory'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("guardian memory leaked into review knowledge: %d %v", leaked, err)
	}
	view := guardianCalls(t, a, 1, "主 Agent",
		guardianCall("m2", "guardian_memory", row{"action": "list"}),
		guardianCall("m3", "guardian_memory", row{"action": "search", "query": "网关"}),
		guardianCall("m4", "guardian_memory", row{"action": "read", "id": memID}),
		guardianCall("m5", "guardian_memory", row{"action": "save", "id": memID, "title": "网关约定", "body": "更新后的网关约定 10.0.0.1"}),
	)
	if items, _ := view[0]["items"].([]any); len(items) != 1 || view[0]["total"] != float64(1) {
		t.Fatalf("guardian memory list: %#v", view[0])
	}
	if view[1]["total"] != float64(1) || view[2]["body"] != "核心网段优先检查网关 10.0.0.1" || view[3]["updated"] != true {
		t.Fatalf("guardian memory search/read/update: %#v", view)
	}
	hits, err := a.guardianRecall(1, "核心网段 网关", 5)
	if err != nil || len(hits) != 1 || hits[0]["title"] != "网关约定" || !strings.Contains(hits[0]["body"].(string), "更新后的") {
		t.Fatalf("guardian recall: %#v %v", hits, err)
	}
	if other, err := a.guardianRecall(2, "核心网段 网关", 5); err != nil || len(other) != 0 {
		t.Fatalf("guardian recall leaked across networks: %#v %v", other, err)
	}
	if err := guardianCallErr(a, 2, "子 Agent 01", guardianCall("x1", "guardian_memory", row{"action": "read", "id": memID})); err == nil {
		t.Fatal("cross-network memory read allowed")
	}
	if err := guardianCallErr(a, 2, "子 Agent 01", guardianCall("x2", "guardian_memory", row{"action": "delete", "id": memID})); err == nil {
		t.Fatal("cross-network memory delete allowed")
	}
	if err := guardianCallErr(a, 1, "主 Agent", guardianCall("s1", "guardian_memory", row{"action": "save", "title": "密码", "body": "password: supersecret123"})); err == nil {
		t.Fatal("guardian memory accepted a credential-like body")
	}

	// Forum: post, reply, read/search, pin, cross-network isolation and delete.
	posted := guardianCalls(t, a, 1, "主 Agent", guardianCall("f1", "post_forum", row{"title": "首轮扫描协作", "body": "请优先核对 10.0.0.1"}))
	topicID := int64(posted[0]["id"].(float64))
	if posted[0]["thread_id"] != posted[0]["id"] {
		t.Fatalf("topic receipt: %#v", posted[0])
	}
	replied := guardianCalls(t, a, 1, "子 Agent 01", guardianCall("f2", "reply_forum", row{"post_id": topicID, "body": "子 Agent 已确认"}))
	replyID := int64(replied[0]["id"].(float64))
	var author string
	if err := a.db.QueryRow(`SELECT author FROM guardian_forum_topics WHERE id=?`, topicID).Scan(&author); err != nil || author != "主 Agent #1" {
		t.Fatalf("guardian topic author=%q err=%v", author, err)
	}
	if err := a.db.QueryRow(`SELECT author FROM guardian_forum_posts WHERE id=?`, replyID).Scan(&author); err != nil || author != "子 Agent 01 #1" {
		t.Fatalf("guardian reply author=%q err=%v", author, err)
	}
	var codePosts int
	if err := a.db.QueryRow(`SELECT count(*) FROM posts`).Scan(&codePosts); err != nil || codePosts != 0 {
		t.Fatalf("guardian forum leaked into code-audit posts: %d %v", codePosts, err)
	}
	reads := guardianCalls(t, a, 1, "主 Agent",
		guardianCall("f3", "read_forum", row{"page": 1}),
		guardianCall("f4", "search_forum", row{"query": "核对"}),
		guardianCall("f5", "read_forum_post", row{"post_id": topicID}),
		guardianCall("f6", "read_forum_post", row{"post_id": replyID}),
	)
	if items, _ := reads[0]["posts"].([]any); len(items) != 1 || reads[1]["total"] != float64(1) {
		t.Fatalf("guardian forum read/search: %#v", reads[:2])
	}
	if reads[2]["title"] != "首轮扫描协作" {
		t.Fatalf("guardian topic read: %#v", reads[2])
	}
	if replies, _ := reads[2]["replies"].([]any); len(replies) != 1 {
		t.Fatalf("guardian topic replies: %#v", reads[2])
	}
	if int64(reads[3]["id"].(float64)) != replyID || int64(reads[3]["thread_id"].(float64)) != topicID {
		t.Fatalf("guardian reply read: %#v", reads[3])
	}
	brief, err := guardianForumBrief(a.db, 1)
	if err != nil || len(brief) != 1 || brief[0]["title"] != "首轮扫描协作" {
		t.Fatalf("guardian forum brief: %#v %v", brief, err)
	}
	startRun := &reviewRun{}
	startRun.assignment.Project = 1
	startSession := &conversation{}
	startInput, err := a.guardianStartInput(startRun, 1, startSession, "初始内网范围", "核对网关与端口")
	if err != nil || !strings.Contains(startInput, "网关约定") || !strings.Contains(startInput, "首轮扫描协作") || startSession.guardianTopic != topicID || startSession.guardianPost != replyID {
		t.Fatalf("guardian start context: %q cursor=%d/%d err=%v", startInput, startSession.guardianTopic, startSession.guardianPost, err)
	}
	// Another member receives new-topic/reply notices once and advances cursors.
	conv := &conversation{}
	if err := a.guardianForumNotices(1, conv, 1, "子 Agent 01"); err != nil {
		t.Fatal(err)
	}
	if len(conv.history) != 1 || !strings.Contains(conv.history[0].Content, "首轮扫描协作") || conv.guardianTopic != topicID {
		t.Fatalf("guardian topic notice: %#v cursor=%d", conv.history, conv.guardianTopic)
	}
	if err := a.guardianForumNotices(1, conv, 1, "子 Agent 01"); err != nil || len(conv.history) != 1 {
		t.Fatalf("guardian notice repeated: %#v %v", conv.history, err)
	}
	if err := a.guardianForumNotices(1, conv, 1, "主 Agent"); err != nil || len(conv.history) != 1 {
		t.Fatalf("own topic should not notify: %#v %v", conv.history, err)
	}
	extra := guardianCalls(t, a, 1, "主 Agent", guardianCall("f2b", "reply_forum", row{"post_id": topicID, "body": "后续补充"}))
	if err := a.guardianForumNotices(1, conv, 1, "子 Agent 01"); err != nil || len(conv.history) != 2 || !strings.Contains(conv.history[1].Content, "后续补充") {
		t.Fatalf("guardian reply notice: %#v %v", conv.history, err)
	}
	guardianCalls(t, a, 1, "主 Agent", guardianCall("f2c", "delete_forum", row{"post_id": int64(extra[0]["id"].(float64))}))

	// A second network cannot read, reply, pin or delete the first network's topics.
	second := guardianCalls(t, a, 2, "主 Agent", guardianCall("p1", "post_forum", row{"title": "测试网主题", "body": "隔离测试"}))
	secondTopic := int64(second[0]["id"].(float64))
	secondView := guardianCalls(t, a, 2, "主 Agent", guardianCall("p2", "read_forum", row{"page": 1}))
	if items, _ := secondView[0]["posts"].([]any); len(items) != 1 || items[0].(map[string]any)["title"] != "测试网主题" {
		t.Fatalf("guardian forum isolation list: %#v", secondView[0])
	}
	missing := guardianCalls(t, a, 2, "主 Agent", guardianCall("p3", "read_forum_post", row{"post_id": topicID}))
	if missing[0]["unavailable"] != true {
		t.Fatalf("cross-network topic readable: %#v", missing[0])
	}
	if err := guardianCallErr(a, 2, "主 Agent", guardianCall("p4", "reply_forum", row{"post_id": topicID, "body": "跨内网回复"})); err == nil {
		t.Fatal("cross-network reply allowed")
	}
	if err := guardianCallErr(a, 2, "主 Agent", guardianCall("p5", "pin_forum", row{"post_id": topicID, "pinned": true})); err == nil {
		t.Fatal("cross-network pin allowed")
	}
	if err := guardianCallErr(a, 2, "主 Agent", guardianCall("p6", "delete_forum", row{"post_id": topicID})); err == nil {
		t.Fatal("cross-network delete allowed")
	}
	if secondTopic <= 0 {
		t.Fatal("second network topic missing")
	}

	// Pin, reply delete and topic delete.
	guardianCalls(t, a, 1, "主 Agent", guardianCall("f7", "pin_forum", row{"post_id": topicID, "pinned": true}))
	var pinned int
	if err := a.db.QueryRow(`SELECT pinned FROM guardian_forum_topics WHERE id=?`, topicID).Scan(&pinned); err != nil || pinned != 1 {
		t.Fatalf("guardian topic pinned=%d err=%v", pinned, err)
	}
	guardianCalls(t, a, 1, "主 Agent", guardianCall("f8", "delete_forum", row{"post_id": replyID}))
	var replies int
	if err := a.db.QueryRow(`SELECT count(*) FROM guardian_forum_posts WHERE topic_id=?`, topicID).Scan(&replies); err != nil || replies != 0 {
		t.Fatalf("guardian reply not deleted: %d %v", replies, err)
	}
	guardianCalls(t, a, 1, "主 Agent", guardianCall("f9", "delete_forum", row{"post_id": topicID}))
	if err := a.db.QueryRow(`SELECT count(*) FROM guardian_forum_topics WHERE id=?`, topicID).Scan(&replies); err != nil || replies != 0 {
		t.Fatalf("guardian topic not deleted: %d %v", replies, err)
	}
	if err := guardianCallErr(a, 1, "主 Agent", guardianCall("f10", "read_forum_post", row{"post_id": topicID})); err != nil {
		t.Fatalf("missing guardian topic should be unavailable, got %v", err)
	}

	// Delete the memory and confirm it disappears from recall.
	guardianCalls(t, a, 1, "主 Agent", guardianCall("m6", "guardian_memory", row{"action": "delete", "id": memID}))
	if hits, err := a.guardianRecall(1, "网关", 5); err != nil || len(hits) != 0 {
		t.Fatalf("deleted guardian memory still recalled: %#v %v", hits, err)
	}
	if !errors.Is(guardianCallErr(a, 1, "主 Agent", guardianCall("f11", "submit_review", row{"title": "x", "body": "y"})), llm.ErrToolProtocol) {
		t.Fatal("guardian task accepted submit_review")
	}
}
