package desk

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
)

func TestGuardianCrudIsolationAndAlerts(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch,source_type) VALUES(1,'测试内网','10.0.0.0/24','','network')`); err != nil {
		t.Fatal(err)
	}
	state := request(t, a, "guardian", nil, 200)
	for _, key := range []string{"assets", "risks", "endpoints", "tools", "tasks", "alerts", "memory", "topics", "posts"} {
		if rows, ok := state[key].([]any); !ok || len(rows) != 0 {
			t.Fatalf("initial %s = %#v", key, state[key])
		}
	}
	// Asset create/update/delete keeps independent IDs.
	created := request(t, a, "guardian", row{"kind": "assets", "action": "save", "data": row{"name": "web-01", "endpoint": "10.0.0.5", "service": "nginx", "version": "1.24", "owner": "张三", "notes": ""}}, 200)
	assetID := created["id"].(float64)
	if assetID != 1 {
		t.Fatal(created)
	}
	request(t, a, "guardian", row{"kind": "assets", "action": "save", "id": assetID, "data": row{"name": "web-01", "endpoint": "10.0.0.6", "service": "nginx", "version": "1.25", "owner": "李四", "notes": "updated"}}, 200)
	request(t, a, "guardian", row{"kind": "assets", "action": "delete", "id": assetID}, 200)
	again := request(t, a, "guardian", row{"kind": "assets", "action": "save", "data": row{"name": "web-02", "endpoint": "", "service": "", "version": "", "owner": "", "notes": ""}}, 200)
	if again["id"].(float64) <= assetID {
		t.Fatalf("deleted guardian ID reused: %v", again)
	}
	// Validation.
	request(t, a, "guardian", row{"kind": "risks", "action": "save", "data": row{"asset": "web-02", "severity": "bad", "status": "open"}}, 400)
	request(t, a, "guardian", row{"kind": "assets", "action": "save", "data": row{"name": ""}}, 400)

	// High risk is stored once as a risk record; it no longer duplicates into alerts.
	risk := request(t, a, "guardian", row{"kind": "risks", "action": "save", "data": row{"asset": "web-02", "severity": "high", "advisory": "CVE-2026-0001", "evidence": "nmap", "status": "open"}}, 200)
	if risk["id"].(float64) != 1 {
		t.Fatal(risk)
	}
	state = request(t, a, "guardian", nil, 200)
	if len(state["risks"].([]any)) != 1 || len(state["alerts"].([]any)) != 0 {
		t.Fatalf("risk/alert duplication: risks=%#v alerts=%#v", state["risks"], state["alerts"])
	}
	request(t, a, "guardian", row{"kind": "risks", "action": "ack", "id": 1, "data": row{"acknowledged": true}}, 200)
	state = request(t, a, "guardian", nil, 200)
	if state["risks"].([]any)[0].(map[string]any)["acknowledged"].(float64) != 1 {
		t.Fatal("risk not acknowledged")
	}

	// Endpoint discovery is agent-only; manual save is rejected.
	request(t, a, "guardian", row{"kind": "endpoints", "action": "save", "data": row{"name": "kali-01", "os": "Linux", "version": "2024.2", "status": "online", "notes": ""}}, 400)
	if err := transaction(a.db, func(tx *sql.Tx) error {
		_, err := reportGuardianEndpoint(tx, 1, guardianEndpointArgs{Name: "web-01", Address: "10.0.0.5", OS: "Linux", Version: "6.1", Ports: "22/tcp,80/tcp", Notes: "sshd + nginx"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// MAC normalization and uniqueness across assets/endpoints.
	var macStored string
	var ack int
	macAsset := request(t, a, "guardian", row{"kind": "assets", "action": "save", "data": row{
		"name": "mac-01", "endpoint": "10.0.0.8", "service": "ssh", "version": "OpenSSH 9",
		"os": "Linux", "mac": "aa-bb-cc-dd-ee-ff", "ports": "22/tcp", "service_list": "22/tcp ssh", "notes": "mac asset",
	}}, 200)
	macID := macAsset["id"].(float64)
	if err := a.db.QueryRow(`SELECT mac FROM guardian_assets WHERE id=?`, macID).Scan(&macStored); err != nil || macStored != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("normalized mac=%q err=%v", macStored, err)
	}
	request(t, a, "guardian", row{"kind": "assets", "action": "save", "data": row{
		"name": "mac-02", "endpoint": "10.0.0.9", "service": "http", "os": "Linux", "mac": "aa:bb:cc:dd:ee:ff", "ports": "80/tcp",
	}}, 400)
	if err := transaction(a.db, func(tx *sql.Tx) error {
		_, e := reportGuardianEndpoint(tx, 1, guardianEndpointArgs{Name: "mac-endpoint", Address: "10.0.0.9", OS: "Linux", MAC: "AA:BB:CC:DD:EE:FF", Ports: "80/tcp", Services: "80/tcp http"})
		return e
	}); err == nil {
		t.Fatal("duplicate MAC accepted for endpoint")
	}
	request(t, a, "guardian", row{"kind": "assets", "action": "ack", "ids": []int64{int64(macID)}, "data": row{"acknowledged": true}}, 200)
	if err := a.db.QueryRow(`SELECT acknowledged FROM guardian_assets WHERE id=?`, macID).Scan(&ack); err != nil || ack != 1 {
		t.Fatalf("asset batch acknowledge ack=%d err=%v", ack, err)
	}

	var epID int64
	if err := a.db.QueryRow(`SELECT id FROM guardian_endpoints WHERE project_id=1 AND address='10.0.0.5'`).Scan(&epID); err != nil {
		t.Fatal(err)
	}
	request(t, a, "guardian", row{"kind": "endpoints", "action": "ack", "ids": []int64{epID}, "data": row{"acknowledged": true}}, 200)
	if err := a.db.QueryRow(`SELECT acknowledged FROM guardian_endpoints WHERE id=?`, epID).Scan(&ack); err != nil || ack != 1 {
		t.Fatalf("endpoint batch acknowledge ack=%d err=%v", ack, err)
	}

	request(t, a, "guardian", row{"kind": "tools", "action": "save", "data": row{"name": "nmap", "description": "port scanner", "params": "-sV", "version": "7.95", "state": "active"}}, 200)
	task := request(t, a, "guardian", row{"kind": "tasks", "action": "save", "data": row{"name": "每日资产巡检", "kind": "scheduled", "scope": "10.0.0.0/24", "interval_minutes": 30, "state": "active", "notes": ""}}, 200)
	state = request(t, a, "guardian", nil, 200)
	taskRow := state["tasks"].([]any)[0].(map[string]any)
	if taskRow["next_run"] == nil || taskRow["last_run"] != nil {
		t.Fatal(taskRow)
	}
	request(t, a, "guardian", row{"kind": "tasks", "action": "run", "id": task["id"]}, 200)
	state = request(t, a, "guardian", nil, 200)
	taskRow = state["tasks"].([]any)[0].(map[string]any)
	if taskRow["last_run"] == nil {
		t.Fatal("task last_run not updated", taskRow)
	}
	if ep := state["endpoints"].([]any)[0].(map[string]any); ep["last_seen"] == nil || ep["address"] != "10.0.0.5" || ep["os"] != "Linux" || ep["ports"] != "22/tcp,80/tcp" || ep["source"] != "agent" {
		t.Fatal("agent endpoint discovery fields missing", ep)
	}

	// Independent memory does not appear in review knowledge.
	request(t, a, "guardian", row{"kind": "memory", "action": "save", "data": row{"title": "资产梳理约定", "body": "核心网段优先", "source": "手动"}}, 200)
	var leaked int
	if err := a.db.QueryRow(`SELECT count(*) FROM knowledge WHERE kind='memory'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("guardian memory leaked into review knowledge: %d %v", leaked, err)
	}
	if rows := request(t, a, "guardian", nil, 200)["memory"].([]any); len(rows) != 1 {
		t.Fatalf("guardian memory missing: %#v", rows)
	}

	// Independent forum replies, pin/lock, delete cascade.
	topic := request(t, a, "guardian", row{"kind": "forum_topics", "action": "save", "data": row{"title": "首轮评估", "body": "讨论范围", "author": "我", "pinned": false, "locked": false}}, 200)
	tid := topic["id"].(float64)
	request(t, a, "guardian", row{"kind": "forum_posts", "action": "save", "data": row{"topic_id": tid, "author": "我", "body": "回复一"}}, 200)
	request(t, a, "guardian", row{"kind": "forum_topics", "action": "pin", "id": tid, "data": row{"pinned": true}}, 200)
	request(t, a, "guardian", row{"kind": "forum_topics", "action": "lock", "id": tid, "data": row{"locked": true}}, 200)
	state = request(t, a, "guardian", nil, 200)
	topics := state["topics"].([]any)
	if len(topics) != 1 {
		t.Fatal(topics)
	}
	topicRow := topics[0].(map[string]any)
	if topicRow["pinned"].(float64) != 1 || topicRow["locked"].(float64) != 1 || topicRow["replies"].(float64) != 1 {
		t.Fatal(topicRow)
	}
	if len(state["posts"].([]any)) != 1 {
		t.Fatal("reply missing")
	}
	request(t, a, "guardian", row{"kind": "forum_topics", "action": "delete", "id": tid}, 200)
	state = request(t, a, "guardian", nil, 200)
	if len(state["topics"].([]any)) != 0 || len(state["posts"].([]any)) != 0 {
		t.Fatal("forum topic cascade failed", state["topics"], state["posts"])
	}
	// Ensure guardian API data shape round-trips JSON.
	raw, _ := json.Marshal(state)
	if !strings.Contains(string(raw), "assets") {
		t.Fatal(string(raw))
	}
}

func TestGuardianNetworkDataIsolation(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch,source_type) VALUES(1,'办公网','10.0.0.0/24','','network'),(2,'测试网','10.1.0.0/24','','network')`); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int64{1, 2} {
		request(t, a, "guardian", row{"kind": "memory", "action": "save", "project_id": pid, "data": row{"title": "约定", "body": "网段 " + strconv.FormatInt(pid, 10), "source": "手动"}}, 200)
		request(t, a, "guardian", row{"kind": "assets", "action": "save", "project_id": pid, "data": row{"name": "host-" + strconv.FormatInt(pid, 10), "endpoint": "10.0.0." + strconv.FormatInt(pid, 10), "service": "http", "version": "", "owner": "", "notes": ""}}, 200)
		request(t, a, "guardian", row{"kind": "risks", "action": "save", "project_id": pid, "data": row{"title": "风险", "asset": "host", "severity": "medium", "advisory": "", "evidence": "证据", "status": "open"}}, 200)
		request(t, a, "guardian", row{"kind": "alerts", "action": "save", "project_id": pid, "data": row{"kind": "risk", "asset": "host", "target": "", "message": "告警", "acknowledged": false}}, 200)
		request(t, a, "guardian", row{"kind": "forum_topics", "action": "save", "project_id": pid, "data": row{"title": "主题", "body": "内容", "author": "我", "pinned": false, "locked": false}}, 200)
	}
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM guardian_assets WHERE project_id=1`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	topicID := request(t, a, "guardian", row{"kind": "forum_topics", "action": "save", "project_id": 1, "data": row{"title": "新主题", "body": "", "author": "我", "pinned": false, "locked": false}}, 200)["id"].(float64)
	request(t, a, "guardian", row{"kind": "forum_posts", "action": "save", "project_id": 2, "data": row{"topic_id": topicID, "author": "我", "body": "跨内网回复"}}, 400)
	request(t, a, "guardian", row{"kind": "forum_posts", "action": "save", "project_id": 1, "data": row{"topic_id": topicID, "author": "我", "body": "同内网回复"}}, 200)
	if err := transaction(a.db, func(tx *sql.Tx) error {
		if _, err := reportGuardianAsset(tx, 1, guardianAssetArgs{Name: "agent-host", Endpoint: "10.0.0.9"}); err != nil {
			return err
		}
		_, err := reportGuardianAsset(tx, 2, guardianAssetArgs{Name: "agent-host", Endpoint: "10.0.0.9"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.QueryRow(`SELECT count(*) FROM guardian_assets WHERE name='agent-host'`).Scan(&count); err != nil || count != 2 {
		t.Fatal("same agent asset overwritten across networks", count, err)
	}
	if err := a.guardianDeleteNetwork(1); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"guardian_assets", "guardian_risks", "guardian_alerts", "guardian_memory"} {
		if err := a.db.QueryRow("SELECT count(*) FROM " + table + " WHERE project_id=1").Scan(&count); err != nil || count != 0 {
			t.Fatalf("network 1 %s not deleted: %d %v", table, count, err)
		}
		if err := a.db.QueryRow("SELECT count(*) FROM " + table + " WHERE project_id=2").Scan(&count); err != nil || count == 0 {
			t.Fatalf("network 2 %s damaged: %d %v", table, count, err)
		}
	}
}

func TestGuardianPromptScopesAreSeparate(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	var codeID, guardianID int64
	var codeBody, guardianBody string
	if err := a.db.QueryRow(`SELECT id,body FROM prompts WHERE scope='code' ORDER BY id LIMIT 1`).Scan(&codeID, &codeBody); err != nil {
		t.Fatal(err)
	}
	if err := a.db.QueryRow(`SELECT id,body FROM prompts WHERE scope='guardian' ORDER BY id LIMIT 1`).Scan(&guardianID, &guardianBody); err != nil {
		t.Fatal(err)
	}
	if codeBody == guardianBody || !strings.Contains(guardianBody, "内网") || !strings.Contains(guardianBody, "report_endpoint") {
		t.Fatalf("unexpected seeded prompts: code=%q guardian=%q", codeBody, guardianBody)
	}
	if guardianID == codeID {
		t.Fatal("prompt scopes share a record")
	}
	// Updating the guardian prompt must not overwrite code prompt versions.
	request(t, a, "prompts", row{"base": guardianID, "scope": "guardian", "body": "内网专用自定义提示词"}, 200)
	request(t, a, "prompts", row{"base": codeID, "scope": "guardian", "body": "作用域错误"}, 400)
	var latestGuardian, latestCode string
	if err := a.db.QueryRow(`SELECT body FROM prompts WHERE scope='guardian' ORDER BY id DESC LIMIT 1`).Scan(&latestGuardian); err != nil || latestGuardian != "内网专用自定义提示词" {
		t.Fatal(latestGuardian, err)
	}
	if err := a.db.QueryRow(`SELECT body FROM prompts WHERE scope='code' ORDER BY id DESC LIMIT 1`).Scan(&latestCode); err != nil || latestCode != codeBody {
		t.Fatal(latestCode, err)
	}
}

func TestGuardianNetworkScanAndApproval(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO clients(id,name,pairing_key,password_hash,group_name,note,last_seen,catalog,remote_api,conversation_api) VALUES(1,'node','',x'','未分组','',unixepoch(),'[]',1,1);
 INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env,api_key) VALUES(1,'model','http://model.invalid','model','responses','high',0,'','saved')`); err != nil {
		t.Fatal(err)
	}
	net := request(t, a, "guardian", row{"kind": "networks", "action": "save", "data": row{"name": "办公网", "scope": "10.0.0.0/24", "client_id": 1, "model_id": 1, "agents": 2, "minutes": 30, "tokens": 100000}}, 200)
	if net["id"].(float64) != 1 {
		t.Fatal(net)
	}
	var netCalls int
	if err := a.db.QueryRow(`SELECT calls_limit FROM projects WHERE id=1`).Scan(&netCalls); err != nil || netCalls != 10000 {
		t.Fatalf("network calls limit=%d err=%v", netCalls, err)
	}
	scan := request(t, a, "guardian", row{"kind": "networks", "action": "scan", "id": 1, "data": row{"prompt": "自定义内网任务提示词"}}, 200)
	tid := int64(scan["task_id"].(float64))
	var scanCalls int
	if err := a.db.QueryRow(`SELECT calls_limit FROM tasks WHERE id=?`, tid).Scan(&scanCalls); err != nil || scanCalls != 10000 {
		t.Fatalf("scan task calls limit=%d err=%v", scanCalls, err)
	}
	var savedPrompt string
	if err := a.db.QueryRow(`SELECT prompt_text FROM tasks WHERE id=?`, tid).Scan(&savedPrompt); err != nil || savedPrompt != "自定义内网任务提示词" {
		t.Fatalf("network prompt not stored: %q %v", savedPrompt, err)
	}
	var guardianScope, codeScope string
	if err := a.db.QueryRow(`SELECT p.scope FROM tasks t JOIN prompts p ON p.id=t.prompt_id WHERE t.id=?`, tid).Scan(&guardianScope); err != nil || guardianScope != "guardian" {
		t.Fatalf("guardian task bound to wrong prompt scope: %q %v", guardianScope, err)
	}
	// Code-review manual tasks also persist a custom prompt; omissions fall back to the system prompt.
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch,source_type,client_id,model_id,agents,agent_models) VALUES(2,'code','https://git.example.org/team/code.git','main','git',1,1,2,'[1]')`); err != nil {
		t.Fatal(err)
	}
	codeTask := request(t, a, "tasks", row{"module": "review", "kind": "snapshot", "project_id": 2, "minutes": 30, "tokens": 100000, "prompt": "自定义代码审计提示词"}, 200)
	if err := a.db.QueryRow(`SELECT prompt_text FROM tasks WHERE id=?`, int64(codeTask["id"].(float64))).Scan(&savedPrompt); err != nil || savedPrompt != "自定义代码审计提示词" {
		t.Fatalf("code task prompt not stored: %q %v", savedPrompt, err)
	}
	if err := a.db.QueryRow(`SELECT p.scope FROM tasks t JOIN prompts p ON p.id=t.prompt_id WHERE t.id=?`, int64(codeTask["id"].(float64))).Scan(&codeScope); err != nil || codeScope != "code" {
		t.Fatalf("code task bound to wrong prompt scope: %q %v", codeScope, err)
	}
	codeState := request(t, a, "state", nil, 200)
	if len(codeState["projects"].([]any)) != 1 || len(codeState["tasks"].([]any)) != 1 {
		t.Fatalf("guardian data leaked into code state: %#v %#v", codeState["projects"], codeState["tasks"])
	}
	pulled := request(t, a, "projects/2/pull", row{}, 200)
	var pulledKind string
	if err := a.db.QueryRow(`SELECT kind FROM tasks WHERE id=?`, int64(pulled["id"].(float64))).Scan(&pulledKind); err != nil || pulledKind != "snapshot" {
		t.Fatalf("pull latest did not create snapshot: %q %v", pulledKind, err)
	}
	request(t, a, "projects/2/pull", row{}, 200)
	var module, kind, sourceType, state string
	if err := a.db.QueryRow(`SELECT module,kind,source_type,state FROM tasks WHERE id=?`, tid).Scan(&module, &kind, &sourceType, &state); err != nil || module != "guardian" || kind != "network" || sourceType != "network" || state != "queued" {
		t.Fatal(module, kind, sourceType, state, err)
	}
	stateView := request(t, a, "guardian", nil, 200)
	if len(stateView["networks"].([]any)) != 1 || len(stateView["scan_tasks"].([]any)) != 1 {
		t.Fatal(stateView["networks"], stateView["scan_tasks"])
	}
	if detail := request(t, a, "tasks/"+strconv.FormatInt(tid, 10), nil, 200); detail["project_name"] != "办公网" {
		t.Fatalf("guardian task detail missing project name: %#v", detail)
	}
	// Guardian tools are protocol-validated, and report tools persist discovered entities.
	calls := []llm.FunctionCall{
		{CallID: "a1", Name: "report_asset", Arguments: `{"name":"web-01","endpoint":"10.0.0.5","service":"http","version":"nginx 1.24","notes":"banner"}`},
		{CallID: "a1e", Name: "report_endpoint", Arguments: `{"name":"web-01","address":"10.0.0.5","os":"Linux","version":"6.1","ports":"22/tcp,80/tcp","notes":"sshd + nginx"}`},
		{CallID: "a2", Name: "report_finding", Arguments: `{"title":"疑似弱配置","asset":"web-01","severity":"high","advisory":"CVE-2026-0001","evidence":"非破坏性指纹匹配"}`},
		{CallID: "a3", Name: "request_approval", Arguments: `{"target":"10.0.0.5","finding":"弱口令登录成功，内部资产未知","plan":"读取主机名和网卡信息","risk":"只读验证"}`},
	}
	args, ok := validateBatch(nil, calls, true, nil)
	if !ok || args[0].GuardianAsset.Name != "web-01" || args[1].GuardianEndpoint.OS != "Linux" || args[2].GuardianFinding.Severity != "high" || args[3].Approval.Target != "10.0.0.5" {
		t.Fatalf("guardian batch validation failed: %#v %v", args, ok)
	}
	if _, ok := validateBatch(nil, calls[3:], false, nil); ok {
		t.Fatal("sub-agent must not request human approval")
	}
	err := transaction(a.db, func(tx *sql.Tx) error {
		if _, err := reportGuardianAsset(tx, 1, args[0].GuardianAsset); err != nil {
			return err
		}
		if _, err := reportGuardianEndpoint(tx, 1, args[1].GuardianEndpoint); err != nil {
			return err
		}
		_, err := reportGuardianFinding(tx, 1, tid, args[2].GuardianFinding)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	stateView = request(t, a, "guardian", nil, 200)
	if len(stateView["assets"].([]any)) != 1 || len(stateView["endpoints"].([]any)) != 1 || len(stateView["risks"].([]any)) != 1 || len(stateView["alerts"].([]any)) != 0 {
		t.Fatal(stateView["assets"], stateView["endpoints"], stateView["risks"], stateView["alerts"])
	}
	ep := stateView["endpoints"].([]any)[0].(map[string]any)
	if ep["os"] != "Linux" || ep["ports"] != "22/tcp,80/tcp" || ep["address"] != "10.0.0.5" || ep["source"] != "agent" {
		t.Fatalf("endpoint discovery not persisted: %#v", ep)
	}
	// A high-severity finding automatically creates one pending human review, without an alert duplicate.
	var findingApproval int64
	if err := a.db.QueryRow(`SELECT id FROM guardian_approvals WHERE call_id='finding:1' AND member='漏洞复核' AND status='pending'`).Scan(&findingApproval); err != nil {
		t.Fatal(err)
	}
	// A request_approval call binds to its pending call, writes the main-agent message, and keeps a decision record.
	if _, err := a.db.Exec(`INSERT INTO guardian_approvals(id,task_id,member,call_id,target,finding,plan,risk,status) VALUES(2,?,'主 Agent','a3','10.0.0.5','弱口令登录成功，内部资产未知','读取主机名和网卡信息','只读验证','pending')`, tid); err != nil {
		t.Fatal(err)
	}
	request(t, a, "guardian", row{"kind": "approvals", "action": "reject", "id": 2, "data": row{"reason": ""}}, 400)
	approved := request(t, a, "guardian", row{"kind": "approvals", "action": "approve", "id": 2, "data": row{"reason": ""}}, 200)
	if approved["status"] != "approved" {
		t.Fatal(approved)
	}
	request(t, a, "guardian", row{"kind": "approvals", "action": "approve", "id": 2, "data": row{"reason": ""}}, 400)
	if findingApproval <= 0 {
		t.Fatal("auto finding approval missing")
	}
	var member int
	var body, msgState string
	if err := a.db.QueryRow(`SELECT member,body,state FROM agent_messages WHERE task_id=? ORDER BY id LIMIT 1`, tid).Scan(&member, &body, &msgState); err != nil || member != 0 || !strings.Contains(body, "人审核通过，可以执行") || msgState != "pending" {
		t.Fatal(member, body, msgState, err)
	}

	request(t, a, "guardian", row{"kind": "approvals", "action": "delete", "id": 2}, 400)
	request(t, a, "guardian", row{"kind": "approvals", "project_id": 2, "action": "delete", "id": 2}, 400)
	request(t, a, "guardian", row{"kind": "approvals", "project_id": 1, "action": "delete", "ids": []int64{2, 999}}, 400)
	request(t, a, "guardian", row{"kind": "approvals", "project_id": 1, "action": "delete", "ids": []int64{2, 2}}, 400)
	if got := request(t, a, "guardian", nil, 200)["approvals"].([]any); len(got) != 2 {
		t.Fatal("invalid deletion removed an approval")
	}
	request(t, a, "guardian", row{"kind": "approvals", "project_id": 1, "action": "delete", "id": 2}, 200)
	if _, err := a.db.Exec(`INSERT INTO guardian_approvals(id,task_id,member,call_id,target,finding,plan)
 VALUES(`+nextRecordID("guardian_approvals")+`,?,'主 Agent','a4','target','finding','plan')`, tid); err != nil {
		t.Fatal(err)
	}
	deleted := request(t, a, "guardian", row{"kind": "approvals", "project_id": 1, "action": "delete", "ids": []int64{findingApproval, 3}}, 200)
	if deleted["deleted"] != float64(2) || len(request(t, a, "guardian", nil, 200)["approvals"].([]any)) != 0 {
		t.Fatal("batch deletion failed", deleted)
	}
	var messages int
	if err := a.db.QueryRow(`SELECT count(*) FROM agent_messages WHERE task_id=?`, tid).Scan(&messages); err != nil || messages != 1 {
		t.Fatal("deleting approvals changed existing decisions", messages, err)
	}
}
