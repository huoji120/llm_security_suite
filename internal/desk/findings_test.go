package desk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"code-review-agent/internal/llm"
)

const findingArgsA = `{"title":"SQL 注入","severity":"medium","path":"app.go","line":42,"cwe":"CWE-89","cause":"用户输入直接拼接进查询语句","chain":"HTTP 参数 id 未校验直接进入 db.Query，攻击者可改变查询条件","evidence":"app.go:42 db.Query(\"select ... \"+id)","impact":"可读取任意表数据","recommendation":"使用参数化查询"}`

func findingTestSetup(t *testing.T) (*App, *string, *sync.Mutex, func()) {
	t.Helper()
	a := workspace(t, t.TempDir())
	var mu sync.Mutex
	mode := "accept"
	reviewCalls := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var req row
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["tool_choice"] != "required" && req["tools"] != nil {
			t.Errorf("reviewer request must force tool_choice=required: %v", req["tool_choice"])
		}
		mu.Lock()
		m := mode
		n := reviewCalls
		reviewCalls++
		mu.Unlock()
		if m == "fail" {
			http.Error(w, "boom", 400)
			return
		}
		if m == "no-tool-then-accept" && n == 0 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(row{
				"choices": []row{{"index": 0, "message": row{"role": "assistant", "content": "我先在思考里继续审核，尚未确认"}, "finish_reason": "stop"}},
				"usage":   row{"total_tokens": 5},
			})
			return
		}
		if m == "bad-args-then-accept" && n == 0 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(row{
				"choices": []row{{"index": 0, "message": row{"role": "assistant", "tool_calls": []row{{"id": "call_bad", "type": "function", "function": row{"name": findingReviewToolName, "arguments": "not-json"}}}}, "finish_reason": "tool_calls"}},
				"usage":   row{"total_tokens": 5},
			})
			return
		}
		if m == "no-tool-then-accept" || m == "bad-args-then-accept" {
			m = "accept"
		}
		var verdict string
		switch m {
		case "accept":
			verdict = `{"decision":"accept","severity":"high","duplicate_of":0,"reason":"证据充分"}`
		case "accept-medium":
			verdict = `{"decision":"accept","severity":"medium","duplicate_of":0,"reason":"审核通过"}`
		case "duplicate":
			verdict = `{"decision":"duplicate","severity":"low","duplicate_of":1,"reason":"与已有漏洞同根因"}`
		case "bad-duplicate":
			verdict = `{"decision":"duplicate","severity":"low","duplicate_of":999,"reason":"不存在"}`
		case "reject":
			verdict = `{"decision":"reject","severity":"low","duplicate_of":0,"reason":"缺少可触发证据"}`
		default:
			http.Error(w, "bad mode", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(row{
			"choices": []row{{"index": 0, "message": row{"role": "assistant", "tool_calls": []row{{"id": "call_review", "type": "function", "function": row{"name": findingReviewToolName, "arguments": verdict}}}}, "finish_reason": "tool_calls"}},
			"usage":   row{"total_tokens": 12},
		})
	}))
	request(t, a, "models", row{"name": "main", "model": "demo", "endpoint": backend.URL, "protocol": "chat", "effort": "high", "key": "fixture", "stream": false}, 200)
	_, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch) VALUES(1,'alpha','demo','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state) VALUES(1,1,1,'review','snapshot','','manual',1,3,1,50000,'running'),(2,1,1,'review','snapshot','','manual',1,3,1,50000,'running');
INSERT INTO members(task_id,name,state) VALUES(1,'主 Agent','running'),(1,'子 Agent 01','running'),(1,'子 Agent 02','completed'),(2,'主 Agent','running');`)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		a.Close()
		backend.Close()
	}
	return a, &mode, &mu, cleanup
}

func submitFindingCall(t *testing.T, a *App, tid int64, member, callID, args string) row {
	t.Helper()
	h, _, err := a.batch(context.Background(), tid, member, nil, []llm.FunctionCall{{Name: "submit_finding", CallID: callID, Arguments: args}}, false, nil, forumDelivery{})
	if err != nil {
		t.Fatal(err)
	}
	var out row
	if err := json.Unmarshal([]byte(h[len(h)-1].Content), &out); err != nil {
		t.Fatal(err, h[len(h)-1].Content)
	}
	return out
}

func TestFindingRelatedIDsPersisted(t *testing.T) {
	a, _, _, cleanup := findingTestSetup(t)
	defer cleanup()

	out := submitFindingCall(t, a, 1, "子 Agent 01", "r1", findingArgsA)
	if out["submitted"] != true {
		t.Fatal(out)
	}
	second := `{"title":"[链路组件] 验证码仅前端校验","severity":"low","path":"login.js","line":10,"cause":"图形验证码校验只发生在前端","chain":"本条为已有漏洞 #1 利用链的必要环节：绕过验证码后可批量尝试 SQL 注入获取账户","evidence":"login.js:10 if (captchaOk) submit()","related_ids":[1],"exploit":"POST /login HTTP/1.1\r\nHost: target\r\n\r\ncaptcha=0000&user=admin"}`
	out2 := submitFindingCall(t, a, 1, "子 Agent 01", "r2", second)
	if out2["submitted"] != true || out2["id"] != float64(2) {
		t.Fatal(out2)
	}
	var stored, exploit string
	if err := a.db.QueryRow(`SELECT related_ids,exploit FROM findings WHERE id=2`).Scan(&stored, &exploit); err != nil {
		t.Fatal(err)
	}
	if stored != "[1]" {
		t.Fatalf("related_ids = %q, want [1]", stored)
	}
	if !strings.Contains(exploit, "POST /login HTTP/1.1") {
		t.Fatalf("exploit = %q", exploit)
	}
	// The first finding must list no relations and no PoC.
	var empty, emptyExp string
	if err := a.db.QueryRow(`SELECT related_ids,exploit FROM findings WHERE id=1`).Scan(&empty, &emptyExp); err != nil || empty != "[]" || emptyExp != "" {
		t.Fatal(empty, emptyExp, err)
	}
	// Agent-facing review payload and list_findings both expose related_ids.
	_, rows, err := a.loadFindingsForReview(1)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range rows {
		id, _ := r["id"].(int64)
		if id == 2 {
			found = true
			if s, ok := r["related_ids"].(fmt.Stringer); !ok || s.String() != "[1]" {
				t.Fatalf("review payload related_ids = %#v", r["related_ids"])
			}
		}
	}
	if !found {
		t.Fatal("finding 2 missing from review payload")
	}
}

func TestFindingSubmitReviewWithdrawAndNotify(t *testing.T) {
	a, mode, mu, cleanup := findingTestSetup(t)
	defer cleanup()

	out := submitFindingCall(t, a, 1, "子 Agent 01", "f1", findingArgsA)
	if out["submitted"] != true || out["id"] != float64(1) || out["severity"] != "high" || out["review"] != "证据充分" {
		t.Fatal(out)
	}
	var sev, state, cause, chain, source, decision, author string
	err := a.db.QueryRow(`SELECT severity,state,cause,chain,source,review_decision,author_member FROM findings WHERE id=1`).Scan(&sev, &state, &cause, &chain, &source, &decision, &author)
	if err != nil || sev != "high" || state != "open" || !strings.Contains(cause, "拼接") || !strings.Contains(chain, "db.Query") || source != "agent" || decision != "accept" || author != "子 Agent 01" {
		t.Fatal(sev, state, cause, chain, source, decision, author, err)
	}
	var post, inbox int
	if err := a.db.QueryRow(`SELECT count(*) FROM posts WHERE project_id=1 AND title LIKE '漏洞提交 #1%'`).Scan(&post); err != nil || post != 1 {
		t.Fatal(post, err)
	}
	if err := a.db.QueryRow(`SELECT count(*) FROM forum_inbox i JOIN posts p ON p.id=i.post_id WHERE p.title LIKE '漏洞提交 #1%' AND i.name='主 Agent' AND i.task_id=1`).Scan(&inbox); err != nil || inbox != 1 {
		t.Fatal("all active members should be notified", inbox, err)
	}
	if err := a.db.QueryRow(`SELECT count(*) FROM forum_inbox i JOIN posts p ON p.id=i.post_id WHERE p.title LIKE '漏洞提交 #1%' AND (i.name='子 Agent 01' OR i.name='子 Agent 02')`).Scan(&inbox); err != nil || inbox != 0 {
		t.Fatal("author/ended members should not get finding inbox notification", inbox, err)
	}

	// Same title/path/line after accept: rejected as duplicate before insert.
	same := submitFindingCall(t, a, 1, "主 Agent", "f2", findingArgsA)
	if same["submitted"] != false || same["duplicate"] != true || same["duplicate_of"] != float64(1) {
		t.Fatal(same)
	}

	// Reviewer duplicate decision with valid duplicate_of.
	mu.Lock()
	*mode = "duplicate"
	mu.Unlock()
	other := strings.Replace(findingArgsA, "SQL 注入", "查询越权", 1)
	dup := submitFindingCall(t, a, 1, "主 Agent", "f3", other)
	if dup["submitted"] != false || dup["duplicate"] != true || dup["duplicate_of"] != float64(1) || dup["reason"] != "与已有漏洞同根因" {
		t.Fatal(dup)
	}
	// Invalid duplicate_of is converted into reject.
	mu.Lock()
	*mode = "bad-duplicate"
	mu.Unlock()
	bad := submitFindingCall(t, a, 1, "主 Agent", "f4", strings.Replace(findingArgsA, "SQL 注入", "其他漏洞", 1))
	if bad["submitted"] != false || bad["rejected"] != true {
		t.Fatal(bad)
	}
	// Explicit reviewer reject.
	mu.Lock()
	*mode = "reject"
	mu.Unlock()
	rej := submitFindingCall(t, a, 1, "主 Agent", "f5", strings.Replace(findingArgsA, "SQL 注入", "误报漏洞", 1))
	if rej["submitted"] != false || rej["rejected"] != true || rej["reason"] != "缺少可触发证据" {
		t.Fatal(rej)
	}
	// Model failure returns business error and does not insert.
	mu.Lock()
	*mode = "fail"
	mu.Unlock()
	failed := submitFindingCall(t, a, 1, "主 Agent", "f6", strings.Replace(findingArgsA, "SQL 注入", "审核失败漏洞", 1))
	if failed["submitted"] != false || !strings.Contains(strOf(failed["error"]), "主模型审核失败") || strings.Contains(strOf(failed["error"]), "操作失败 (") {
		t.Fatal(failed)
	}
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM findings`).Scan(&count); err != nil || count != 1 {
		t.Fatal("non-accepted findings must not be inserted", count, err)
	}

	// Second accepted finding by primary agent, with reviewer severity calibration.
	mu.Lock()
	*mode = "accept-medium"
	mu.Unlock()
	second := strings.Replace(findingArgsA, "SQL 注入", "路径穿越", 1)
	second = strings.Replace(second, `"app.go"`, `"files.go"`, 1)
	out2 := submitFindingCall(t, a, 1, "主 Agent", "f7", second)
	if out2["submitted"] != true || out2["id"] != float64(2) || out2["severity"] != "medium" {
		t.Fatal(out2)
	}

	// Withdraw requires task ownership.
	withdraw := func(tid int64, member string, findingID int64) row {
		t.Helper()
		args := encode(row{"finding_id": findingID, "reason": "复核后确认是误报"})
		h, _, err := a.batch(context.Background(), tid, member, nil, []llm.FunctionCall{{Name: "withdraw_finding", CallID: "w", Arguments: args}}, false, nil, forumDelivery{})
		if err != nil {
			t.Fatal(err)
		}
		var out row
		if err := json.Unmarshal([]byte(h[len(h)-1].Content), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if w := withdraw(2, "主 Agent", 1); w["withdrawn"] != false || !strings.Contains(strOf(w["error"]), "只能撤回本任务") {
		t.Fatal("another task must not withdraw finding", w)
	}
	if w := withdraw(1, "子 Agent 01", 1); w["withdrawn"] != true || w["finding_id"] != float64(1) {
		t.Fatal(w)
	}
	var wstate, wreason string
	var wat int64
	if err := a.db.QueryRow(`SELECT state,withdrawn_reason,coalesce(withdrawn_at,0) FROM findings WHERE id=1`).Scan(&wstate, &wreason, &wat); err != nil || wstate != "withdrawn" || wreason != "复核后确认是误报" || wat == 0 {
		t.Fatal(wstate, wreason, wat, err)
	}
	if w := withdraw(1, "子 Agent 01", 1); w["withdrawn"] != true || w["already"] != true {
		t.Fatal(w)
	}
	if w := withdraw(1, "子 Agent 01", 999); w["withdrawn"] != false || !strings.Contains(strOf(w["error"]), "不存在") {
		t.Fatal(w)
	}

	// list_findings sees all states and filters by severity.
	h, _, err := a.batch(context.Background(), 1, "主 Agent", nil, []llm.FunctionCall{{Name: "list_findings", CallID: "l1", Arguments: `{"page":1}`}}, false, nil, forumDelivery{})
	if err != nil {
		t.Fatal(err)
	}
	var list row
	if err := json.Unmarshal([]byte(h[len(h)-1].Content), &list); err != nil {
		t.Fatal(err)
	}
	if list["total"] != float64(2) || len(list["findings"].([]any)) != 2 {
		t.Fatal(list)
	}
	h, _, err = a.batch(context.Background(), 1, "主 Agent", nil, []llm.FunctionCall{{Name: "list_findings", CallID: "l2", Arguments: `{"severity":"medium"}`}}, false, nil, forumDelivery{})
	if err != nil {
		t.Fatal(err)
	}
	list = row{}
	_ = json.Unmarshal([]byte(h[len(h)-1].Content), &list)
	if list["total"] != float64(1) || len(list["findings"].([]any)) != 1 {
		t.Fatal(list)
	}

	// submit_review receipt includes current findings brief.
	h, _, err = a.batch(context.Background(), 1, "子 Agent 01", nil, []llm.FunctionCall{{Name: "submit_review", CallID: "r1", Arguments: `{"title":"阶段报告","body":"已发现并撤回漏洞"}`}}, false, nil, forumDelivery{})
	if err != nil {
		t.Fatal(err)
	}
	var receipt row
	if err := json.Unmarshal([]byte(h[len(h)-1].Content), &receipt); err != nil {
		t.Fatal(err)
	}
	if findings, ok := receipt["findings"].([]any); !ok || len(findings) != 2 {
		t.Fatal("submit_review receipt missing findings", receipt)
	}
}

func TestFindingReviewNeedsToolCallVerdict(t *testing.T) {
	for _, m := range []string{"no-tool-then-accept", "bad-args-then-accept"} {
		t.Run(m, func(t *testing.T) {
			a, mode, mu, cleanup := findingTestSetup(t)
			defer cleanup()
			mu.Lock()
			*mode = m
			mu.Unlock()
			out := submitFindingCall(t, a, 1, "子 Agent 01", "f1", findingArgsA)
			if out["submitted"] != true || out["id"] != float64(1) {
				t.Fatalf("reviewer invalid/incomplete response must keep reviewing until a valid verdict tool call: %v", out)
			}
		})
	}
}

func TestFindingVerdictToolParsingAndErrors(t *testing.T) {
	existing := map[int64]row{1: {"id": int64(1)}}
	draft := findingDraft{Title: "T", Severity: "medium", Path: "a.go", Cause: "c", Chain: "ch", Evidence: "e"}
	got, err := parseFindingVerdict(`{"decision":"accept","severity":"high","duplicate_of":0,"reason":"ok"}`, existing, draft)
	if err != nil || got.Decision != "accept" || got.Severity != "high" || got.Reason != "ok" {
		t.Fatal(got, err)
	}
	got, err = parseFindingVerdict(`{"decision":"duplicate","severity":"low","duplicate_of":1,"reason":"same"}`, existing, draft)
	if err != nil || got.Decision != "duplicate" || got.DuplicateOf != 1 {
		t.Fatal(got, err)
	}
	got, err = parseFindingVerdict(`{"decision":"duplicate","severity":"low","duplicate_of":999,"reason":"bad"}`, existing, draft)
	if err != nil || got.Decision != "reject" || !strings.Contains(got.Reason, "编号无效") {
		t.Fatalf("invalid duplicate id should become reject: %+v %v", got, err)
	}
	got, err = parseFindingVerdict(`{"decision":"reject","severity":"low","duplicate_of":0}`, existing, draft)
	if err != nil || got.Decision != "reject" || got.Reason == "" {
		t.Fatal(got, err)
	}
	for _, tc := range []struct {
		args string
		want string
	}{
		{`{"decision":"accept","severity":"critical","duplicate_of":0,"reason":"x"}`, "severity"},
		{`{"decision":"maybe","severity":"low","duplicate_of":0,"reason":"x"}`, "decision"},
		{`{"decision":"reject","severity":"low","duplicate_of":0,"reason":"x","extra":1}`, "JSON"},
		{`not-json`, "JSON"},
	} {
		_, err := parseFindingVerdict(tc.args, existing, draft)
		if err == nil || !strings.Contains(publicError(err), tc.want) || strings.Contains(publicError(err), "操作失败 (") {
			t.Fatalf("%s -> %v", tc.args, err)
		}
	}
	// Model/network failures map to actionable messages instead of error types.
	// Model/network failures map to actionable messages instead of error types.
	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "超时"},
		{errors.New("openai status 401: unauthorized"), "认证失败"},
		{errors.New("openai status 429: rate limited"), "限流"},
		{errors.New("openai status 503: overloaded"), "暂不可用"},
		{errors.New("openai responses: stream ended without response.completed: unexpected EOF"), "中断"},
		{errors.New("dial tcp: connection refused"), "无法连接"},
	} {
		msg := publicError(reviewFailure(tc.err))
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "操作失败 (") {
			t.Fatalf("%v -> %s", tc.err, msg)
		}
	}
}

func TestFindingReviewCountsBudgetAndSnapshotInjection(t *testing.T) {
	a, _, _, cleanup := findingTestSetup(t)
	defer cleanup()
	draft := findingDraft{Title: "T", Severity: "high", Path: "a.go", Cause: "c", Chain: "ch", Evidence: "e"}
	if err := draft.validate(); err != nil {
		t.Fatal(err)
	}
	m := &meter{limit: 1000, last: map[uint64]int64{}, cancel: func(error) {}, save: func(int64) error { return nil }}
	run := &reviewRun{ctx: context.Background(), task: 1, meter: m}
	out := a.reviewFinding(run.ctx, run, 1, "主 Agent", draft)
	if out.Err != nil || out.Review.Decision != "accept" {
		t.Fatal(out)
	}
	if m.total != 12 {
		t.Fatal("review usage must be counted in task budget", m.total)
	}
	if _, err := a.db.Exec(`INSERT INTO findings(project_id,title,severity,path,line,evidence,recommendation,impact,cwe,state,source,author_task) VALUES(1,'已有漏洞','low','x.go',1,'e','r','i','CWE-1','open','agent',1)`); err != nil {
		t.Fatal(err)
	}
	s := &conversation{history: []llm.Message{{Role: llm.RoleSystem, Content: "sys"}}}
	if err := a.injectFindingsSnapshot(1, s, false); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 2 || !strings.Contains(s.history[1].Content, "已有漏洞") {
		t.Fatal(s.history)
	}
	if err := a.injectFindingsSnapshot(1, s, false); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 2 {
		t.Fatal("unchanged findings should not be injected twice", len(s.history))
	}
	// After a compression that dropped the snapshot, the marker is gone and
	// the next call must re-inject it even if the digest is unchanged.
	s.findingsStamp = ""
	if err := a.injectFindingsSnapshot(1, s, false); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 2 {
		t.Fatal("snapshot surviving compaction should not duplicate", len(s.history))
	}
	s.history = s.history[:1]
	s.findingsStamp = ""
	if err := a.injectFindingsSnapshot(1, s, false); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 2 {
		t.Fatal("dropped snapshot must be re-injected after compaction", len(s.history))
	}
	if err := a.injectFindingsSnapshot(1, s, true); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 3 {
		t.Fatal("forced refresh after compaction must inject", len(s.history))
	}
	if _, err := a.db.Exec(`UPDATE findings SET state='withdrawn',withdrawn_reason='错误' WHERE title='已有漏洞'`); err != nil {
		t.Fatal(err)
	}
	if err := a.injectFindingsSnapshot(1, s, false); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 4 || !strings.Contains(s.history[3].Content, "错误") {
		t.Fatal("changed findings should be re-injected", len(s.history))
	}
}

func TestSkillDirectActiveMigrationAndBulkManagement(t *testing.T) {
	root := t.TempDir()
	a := workspace(t, root)
	request(t, a, "models", row{"name": "main", "model": "demo", "endpoint": "https://example.test", "protocol": "chat", "effort": "high", "key": "fixture"}, 200)
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch) VALUES(1,'alpha','demo','main');INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',1,1,1,50000);`); err != nil {
		t.Fatal(err)
	}
	request(t, a, "knowledge", row{"kind": "skill", "title": "分页检查", "body": "检查空列表与最后一页 orderCursor"}, 200)
	var id int64
	var state string
	if err := a.db.QueryRow(`SELECT id,state FROM knowledge WHERE title='分页检查'`).Scan(&id, &state); err != nil || state != "active" {
		t.Fatal("new skill must be active immediately", id, state, err)
	}
	if hits, err := a.rank("skill", "orderCursor", 3); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	// Archive / restore in bulk.
	request(t, a, "knowledge/batch", row{"kind": "skill", "ids": []int64{id}, "state": "archived"}, 200)
	if hits, err := a.rank("skill", "orderCursor", 3); err != nil || len(hits) != 0 {
		t.Fatal("archived skill must not be recommended", hits, err)
	}
	// Archived skills are visible through the skill listing regardless of q.
	if rows, err := query(a.db, `SELECT id,state FROM knowledge WHERE kind='skill' AND id=?`, id); err != nil || len(rows) != 1 || rows[0]["state"] != "archived" {
		t.Fatal(rows, err)
	}
	request(t, a, "knowledge/batch", row{"kind": "skill", "ids": []int64{id}, "state": "active"}, 200)
	if hits, err := a.rank("skill", "orderCursor", 3); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	// Simulate a legacy pending skill, then restart to verify migration.
	if _, err := a.db.Exec(`INSERT INTO knowledge(kind,title,body,state) VALUES('skill','旧技能','旧流程','pending')`); err != nil {
		t.Fatal(err)
	}
	a.Close()
	a = workspace(t, root)
	defer a.Close()
	if err := a.db.QueryRow(`SELECT state FROM knowledge WHERE title='旧技能'`).Scan(&state); err != nil || state != "active" {
		t.Fatal("legacy pending skill must migrate to active", state, err)
	}
	// Permanent delete removes the skill and its index rows.
	request(t, a, "knowledge/delete", row{"kind": "skill", "ids": []int64{id}}, 200)
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM knowledge WHERE id=?`, id).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	for _, bad := range []row{
		{"kind": "skill", "ids": []int64{}, "state": "archived"},
		{"kind": "skill", "ids": []int64{1}, "state": "pending"},
		{"kind": "memory", "ids": []int64{1}, "state": "archived"},
	} {
		request(t, a, "knowledge/batch", bad, 400)
	}
}
