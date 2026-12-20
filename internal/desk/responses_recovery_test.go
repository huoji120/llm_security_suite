package desk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
)

func TestResponsesBrokenStreamRetry(t *testing.T) {
	first := `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc","call_id":"one","name":"submit_review","arguments":""}}` + "\n\n"
	cases := []string{first + `data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"body\":"}` + "\n\n", first + `data: {"type":"response.output_item.done","item":`, first + `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"one","arguments":"{\"title\":\"broken"}]}}` + "\n\n", `data: {"type":"error","error":{"code":"stream_interrupted","message":"stream interrupted"}}` + "\n\n"}
	for i, raw := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, raw)
			}))
			defer server.Close()
			client := llm.NewOpenAIClient(config.OpenAIConfig{BaseURL: server.URL, Model: "demo", APIKey: "fixture", APIInterface: "responses", Stream: true, TimeoutSeconds: 2})
			resp, err := client.ChatTools(t.Context(), []llm.Message{{Role: llm.RoleUser, Content: "test"}}, reviewTools, nil)
			if len(resp.Calls) != 0 || err == nil || transientModelFailure(err) == "" {
				t.Fatalf("did not classify truncated stream: %v", err)
			}
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				result, last := retryModel(t.Context(), func() (llm.ToolResponse, error) { attempts++; return resp, err }, func(string) {})
				if attempts != 11 || len(result.Calls) != 0 || last == nil || !strings.Contains(last.Error(), "10 次") {
					t.Fatal(attempts, last)
				}
			})
		})
	}
}
func TestSubmitReviewLongReportAndSSE(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	body := strings.Repeat("报告正文，核对版本。\n", 1600)
	args := encode(row{"title": "报告", "body": body})
	wireArgs := fmt.Sprintf(`{ "title": "报告", "body": %s }`, encode(body))
	if len(args) < 32000 {
		t.Fatal("fixture does not exercise old limits")
	}
	for _, tc := range []struct {
		title, final string
		valid        bool
	}{{"omitted", "", true}, {"reformatted", wireArgs, true}, {"conflicting", `{"title":"其他","body":"不一致"}`, false}} {
		t.Run(tc.title, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				send := func(v row) { fmt.Fprintf(w, "data: %s\n\n", encode(v)) }
				item := row{"type": "function_call", "id": "fc1", "name": "submit_review", "call_id": tc.title, "status": "completed"}
				send(row{"type": "response.function_call_arguments.done", "arguments": args, "item_id": "fc1", "output_index": 0})
				if tc.final != "" {
					item["arguments"] = tc.final
				}
				send(row{"type": "response.output_item.done", "output_index": 0, "item": item})
				send(row{"type": "response.completed", "response": row{"status": "completed", "output": []row{item}}})
			}))
			defer server.Close()
			client := llm.NewOpenAIClient(config.OpenAIConfig{BaseURL: server.URL, Model: "demo", APIKey: "fixture", APIInterface: "responses", Stream: true, TimeoutSeconds: 2})
			response, e := client.ChatTools(t.Context(), []llm.Message{{Role: llm.RoleUser, Content: "test"}}, reviewTools, nil)
			if !tc.valid {
				if !errors.Is(e, llm.ErrToolProtocol) || len(response.Calls) > 0 {
					t.Fatal("conflict accepted", e)
				}
				return
			}
			if e != nil || len(response.Calls) != 1 || response.Calls[0].Arguments != args {
				t.Fatal("lost long report", e)
			}
			_, done, e := a.batch(context.Background(), 1, "tester", nil, response.Calls, false, nil, forumDelivery{})
			if e != nil || !done {
				t.Fatal("submit failed", e)
			}
			var saved string
			if e = a.db.QueryRow(`SELECT body FROM posts ORDER BY id DESC LIMIT 1`).Scan(&saved); e != nil || saved != body {
				t.Fatal("truncated report", e)
			}
		})
	}
	bad := []llm.FunctionCall{{Name: "submit_review", CallID: "bad", Arguments: encode(row{"title": "报告", "body": strings.Repeat("x", reviewBodyLimit+1)})}}
	if _, ok := validateBatch(nil, bad, false, nil); ok || !strings.Contains(protocolReason(llm.ErrToolProtocol, bad), "65537/65536") {
		t.Fatal("report size validation")
	}
	var arg json.SyntaxError
	arg.Offset = 17
	if !strings.Contains(protocolReason(&llm.ToolProtocolError{Kind: "arguments must be a complete JSON object", Err: &arg}, nil), "17") {
		t.Fatal("missing error location")
	}
}
