package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

func TestContextSettingsMigration(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	if _, err := a.db.Exec(`ALTER TABLE models ADD COLUMN compact_threshold INTEGER NOT NULL DEFAULT 0;
 INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env,compact_threshold) VALUES(8,'demo','test','demo','responses','high',1,'',5000)`); err != nil {
		t.Fatal(err)
	}
	p := row{"trigger": "overflow", "first": "client", "trim_interval": 7, "trim_percent": 64, "keep_rounds": 2, "compact_percent": 75}
	request(t, a, "settings/context", p, 200)
	p["trim_interval"] = 0
	request(t, a, "settings/context", p, 400)
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	v := request(t, a, "settings/context", nil, 200)
	if v["trim_interval"] != float64(7) || v["trim_percent"] != float64(64) || v["first"] != "client" || v["trigger"] != "overflow" {
		t.Fatal(v)
	}
	var supported bool
	if err := a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM inline_support WHERE model_id=8)`).Scan(&supported); err != nil || !supported {
		t.Fatal(err, supported)
	}
}
func contextFixture(t *testing.T) *reviewRun {
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	h := []llm.Message{
		{Role: llm.RoleSystem, Content: "系统原文 <think>保留</think>"}, {Role: llm.RoleUser, Content: "用户原文 A\nB"},
		{Role: llm.RoleUser, Name: "context_summary", Content: "之前的摘要"},
		{Type: "function_call", CallID: "old", Name: "read_forum", Arguments: "{}", Reasoning: strings.Repeat("old-think", 100)},
		{Type: "function_call_output", CallID: "old", Content: strings.Repeat("历史结果", 600)},
		{Type: "reasoning", Content: `{"type":"reasoning","encrypted_content":"opaque-latest"}`},
		{Role: llm.RoleAssistant, Content: "最新回答"},
		{Type: "function_call", CallID: "a", Name: "read_forum", Arguments: "{}", Reasoning: "recent-think"},
		{Type: "function_call", CallID: "b", Name: "read_forum", Arguments: "{}"},
		{Type: "function_call_output", CallID: "a", Content: "result-1"}, {Type: "function_call_output", CallID: "b", Content: "result-2"},
	}
	return &reviewRun{task: 1, ctx: ctx, live: &liveSession{doc: sessionDoc{Window: 10000, State: "running", Members: make([]memberView, 2), Boundaries: make([]boundary, 2)}}, policy: contextPolicy{Trigger: "overflow", First: "server", Keep: 1, TrimPercent: 10, TrimInterval: 5}, continuation: true, meter: &meter{limit: 100000, cancel: cancel, last: map[uint64]int64{}, save: func(int64) error { return nil }}, sessions: []conversation{{}, {round: 2, history: h, previousID: "old-chain", deltaAt: 9}}}
}
func TestTrimSpacingNoWorkAndRestore(t *testing.T) {
	r := contextFixture(t)
	s := &r.sessions[1]
	h := slices.Clone(s.history)
	c := r.cycle(1, nil)
	if err := c.prepare(); err != nil {
		t.Fatal(err)
	}
	c.commit()
	if !c.trimmed || !slices.Equal(s.history[:3], h[:3]) || !slices.Equal(s.history[4:], h[5:]) || s.history[3].Role != llm.RoleTool || !utf8.ValidString(s.history[3].Content) || len(s.history[3].Content) > 512 || !strings.Contains(s.history[3].Content, "历史结果") || s.previousID != "" || !slices.Contains(s.retired, "old") {
		t.Fatal("lost anchors, summary, result or latest batch")
	}
	r.live.commit(1, r, false)
	var snapshot sessionDoc
	if err := json.Unmarshal([]byte(encode(r.live.doc)), &snapshot); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encode(snapshot), "recent-think") {
		t.Fatal("raw reasoning persisted")
	}
	want := s.nextTrim
	r.live.doc = snapshot
	r.sessions = make([]conversation, 2)
	if _, err := r.startSession(wire.Submission{Total: 1}); err != nil {
		t.Fatal(err)
	}
	s = &r.sessions[1]
	if s.nextTrim != want || !slices.Contains(s.retired, "old") || !slices.Equal(s.history[:3], h[:3]) {
		t.Fatal("checkpoint lost interval or anchors")
	}
	s.history = append([]llm.Message{}, h[:3]...)
	s.history = append(s.history, h[5:]...)
	s.observed = 1200
	c = r.cycle(1, nil)
	if err := c.prepare(); err != nil || c.changed || !c.trimChecked {
		t.Fatal("nothing removable", err)
	}
	c.commit()
	if s.nextTrim != 1700 {
		t.Fatal(s.nextTrim)
	}
	for _, n := range []int64{1200, 1250, 1699, 1700} {
		s.observed = n
		c = r.cycle(1, nil)
		if err := c.prepare(); err != nil || c.changed || c.trimChecked != (n == 1700) {
			t.Fatal(n, err, c.trimChecked)
		}
		c.commit()
	}
	if err := c.recover(); err == nil || !strings.Contains(err.Error(), "没有可继续裁剪") {
		t.Fatal(err)
	}
	if r.live.doc.Members[1].Trims != 1 {
		t.Fatal("counted no-op as trim")
	}
}
func TestEmergencyTrimOrderAndStop(t *testing.T) {
	r := contextFixture(t)
	r.policy.TrimPercent = 0
	c := r.cycle(1, nil)
	if err := c.prepare(); err != nil || c.trimChecked {
		t.Fatal(err)
	}
	for step := range 4 {
		previous := c.size
		if err := c.recover(); err != nil || c.size >= previous {
			t.Fatal(step, err)
		}
		if !slices.Equal(c.history[:3], c.original[:3]) || !slices.Equal(c.history[len(c.history)-6:], c.original[5:]) {
			t.Fatal("damaged protected history")
		}
		switch step {
		case 0:
			if c.history[3].Reasoning != "" || c.history[3].Arguments != "{}" || c.history[4] != c.original[4] {
				t.Fatal("must trim reasoning first")
			}
		case 1:
			if c.history[3].Role != llm.RoleTool || !strings.HasSuffix(c.history[3].Content, c.original[4].Content) {
				t.Fatal("must retain result after removing pair")
			}
		case 2:
			if !strings.Contains(c.history[3].Content, "已裁剪") {
				t.Fatal("expected shortened result")
			}
		case 3:
			if len(c.history) != 9 {
				t.Fatal("older result not retired")
			}
		}
	}
	if c.recover() == nil {
		t.Fatal("unbounded recovery")
	}
	h := []llm.Message{c.original[0], c.original[1], {Role: llm.RoleAssistant, Content: "old"}, {Role: llm.RoleAssistant, Content: "latest", Reasoning: "latest-reasoning"}}
	if recentStart(h, 1) != 3 || recentStart(c.original, 2) != 3 {
		t.Fatal("answer or multiple batches not protected")
	}
}
func TestCompressionFallbackAndRebase(t *testing.T) {
	for _, mode := range []string{"overflow", "client-first", "server-replay", "threshold"} {
		t.Run(mode, func(t *testing.T) {
			a := workspace(t, t.TempDir())
			defer a.Close()
			if _, err := a.db.Exec(`INSERT INTO clients(id,name,pairing_key,password_hash,group_name,note) VALUES(1,'test','',x'','','');INSERT INTO projects(id,name,source,branch,client_id) VALUES(1,'demo','alias','main',1);INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','test','demo','responses','high',1,'');INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,1,'review','snapshot','','manual',1,1,1,50000)`); err != nil {
				t.Fatal(err)
			}
			run := contextFixture(t)
			run.policy.TrimPercent = 0
			// Put the threshold between the original and summarized histories;
			// adding advertised tools must not move both above a fixed token cap.
			before := llm.EstimateInput(run.sessions[1].history, reviewTools[:len(reviewTools)-1])
			old := llm.EstimateInput(run.sessions[1].history[2:5], nil)
			run.live.doc.Window = int((before - old/2) * 2)
			run.policy.CompactPercent = 50
			if mode != "overflow" {
				run.policy.Trigger = "threshold"
			}
			if mode == "client-first" {
				run.policy.First = "client"
			}
			original := run.sessions[1].history
			var order []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body row
				json.NewDecoder(r.Body).Decode(&body)
				input := encode(body["input"])
				if body["tools"] == nil {
					if body["previous_response_id"] != nil || strings.Contains(input, "result-1") || !strings.Contains(input, "之前的摘要") {
						t.Error("wrong summary boundaries")
					}
					if r.URL.Path == "/responses/compact" {
						order = append(order, "server")
						if mode == "overflow" || mode == "threshold" {
							w.WriteHeader(404)
							return
						}
						fmt.Fprint(w, `{"object":"response.compaction","output":[{"type":"compaction","encrypted_content":"packed"}]}`)
						return
					}
					order = append(order, "client")
					if mode == "client-first" {
						w.WriteHeader(422)
						return
					}
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"merged"}]}]}`)
					return
				}
				switch body["previous_response_id"] {
				case "old-chain":
					order = append(order, "reject")
					w.WriteHeader(400)
					fmt.Fprint(w, `{"error":{"code":"context_length_exceeded"}}`)
					return
				case "new-chain":
					order = append(order, "delta")
					if len(body["input"].([]any)) != 1 || !strings.Contains(input, "fresh") {
						t.Error("not incremental")
					}
					fmt.Fprint(w, `{"status":"completed","id":"last","output":[{"type":"function_call","name":"read_forum","arguments":"{}","call_id":"last"}]}`)
					return
				case nil:
					items := body["input"].([]any)
					if len(items) < 5 || items[0].(row)["content"] != original[0].Content || items[1].(row)["content"] != original[1].Content || !strings.Contains(input, "opaque-latest") || !strings.Contains(input, "result-2") || !strings.Contains(input, "最新回答") || strings.Contains(input, "历史结果") {
						t.Error("incorrect anchor/tail replay")
					}
					if mode == "server-replay" && strings.Contains(input, "packed") {
						order = append(order, "bad-item")
						w.WriteHeader(400)
						fmt.Fprint(w, `{"error":{"code":"invalid_encrypted_content"}}`)
						return
					}
					if !strings.Contains(input, "merged") && !strings.Contains(input, "packed") {
						t.Error("missing summary")
					}
					order = append(order, "full")
					fmt.Fprint(w, `{"status":"completed","id":"new-chain","output":[{"type":"function_call","name":"read_forum","arguments":"{}","call_id":"fresh"}]}`)
				default:
					t.Error("unknown chain")
				}
			}))
			defer server.Close()
			run.model = llm.NewOpenAIClient(config.OpenAIConfig{BaseURL: server.URL, Model: "test", APIKey: "fixture", TimeoutSeconds: 3})
			for range 2 {
				if _, err := a.turn(run, 1, "demo", "ignored", false, 1); err != nil {
					t.Fatal(err, order)
				}
				run.sessions[1].round++
			}
			want := map[string]string{"overflow": "reject server client full delta", "threshold": "server client full delta", "client-first": "client server full delta", "server-replay": "server bad-item client full delta"}[mode]
			if strings.Join(order, " ") != want {
				t.Fatal(order)
			}
			var count int
			if err := a.db.QueryRow(`SELECT count(*) FROM calls`).Scan(&count); err != nil || count != 2 {
				t.Fatal("tool replay", count, err)
			}
		})
	}
}
