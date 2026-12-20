package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code-review-agent/internal/config"
)

func TestChatSummaryAndProtectedBatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
			Tools    []any            `json:"tools"`
			Limit    int              `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Tools) == 0 {
			if len(body.Messages) != 2 || body.Limit != 128 || strings.Contains(fmt.Sprint(body.Messages), "ephemeral") || !strings.Contains(fmt.Sprint(body.Messages), "old result") {
				t.Error("summary leaked reasoning or lost evidence")
			}
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"prior evidence","reasoning_content":"private"}}]}`)
			return
		}
		if len(body.Messages) != 6 || body.Messages[0]["content"] != "system" || body.Messages[1]["content"] != "user" || body.Messages[3]["reasoning_content"] != "ephemeral" || len(body.Messages[3]["tool_calls"].([]any)) != 2 || body.Messages[4]["tool_call_id"] != "a" || body.Messages[5]["tool_call_id"] != "b" {
			t.Error("invalid protected batch")
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	client := NewOpenAIClient(config.OpenAIConfig{BaseURL: server.URL, APIKey: "fixture", Model: "demo", APIInterface: "chat", TimeoutSeconds: 3, MaxOutputTokens: 250})
	batch := []Message{{Type: "function_call", CallID: "a", Name: "one", Arguments: "{}", Reasoning: "ephemeral"}, {Type: "function_call", CallID: "b", Name: "two", Arguments: "{}"}, {Type: "function_call_output", CallID: "a", Content: "old result"}, {Type: "function_call_output", CallID: "b", Content: "another"}}
	summary, err := client.CompactHistory(context.Background(), batch, false, 128)
	if err != nil || len(summary) != 1 || !strings.Contains(summary[0].Content, "prior evidence") || strings.Contains(summary[0].Content, "private") {
		t.Fatal(err, summary)
	}
	history := append([]Message{{Role: RoleSystem, Content: "system"}, {Role: RoleUser, Content: "user"}, summary[0]}, batch...)
	if _, err = client.ChatTools(context.Background(), history, []ToolDefinition{{Type: "function", Name: "one", Parameters: json.RawMessage(`{"type":"object"}`)}}, nil); err != nil {
		t.Fatal(err)
	}
}
func TestContextAdmissionBoundary(t *testing.T) {
	for _, m := range []string{"context_length_exceeded", "maximum context length is 8192", "上下文过长", "input exceeds the context window"} {
		if admissionError("", m) != ErrContextOverflow {
			t.Fatal(m)
		}
	}
	for _, m := range []string{"openai native text exceeds 999 bytes", "bufio.Scanner: token too long", "insufficient_quota", "rate_limit_exceeded", "max_output_tokens", "context_management disabled"} {
		if admissionError("", m) != nil {
			t.Fatal(m)
		}
	}
}
