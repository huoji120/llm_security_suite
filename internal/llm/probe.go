package llm

import (
	"context"
	"encoding/json"
	"net/http"

	"code-review-agent/internal/config"
)

// ProbeToolCall validates the same native protocol used by the desk, but
// advertises only a synthetic function and never executes model output.
func ProbeToolCall(ctx context.Context, cfg config.OpenAIConfig) error {
	client := NewOpenAIClient(cfg)
	client.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx = WithParallelToolCalls(WithModelWindow(ctx, cfg.MaxContextTokens))
	tool := ToolDefinition{Type: "function", Name: "connection_test", Description: "Confirm this test request.", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}
	result, err := client.ChatTools(ctx, []Message{{Role: RoleUser, Content: "Call connection_test exactly once with {}. Do not output text."}}, []ToolDefinition{tool}, nil)
	if err != nil {
		return err
	}
	if len(result.Calls) != 1 || result.Calls[0].Name != tool.Name {
		return ErrToolProtocol
	}
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(result.Calls[0].Arguments), &args) != nil || args == nil || len(args) != 0 {
		return ErrToolProtocol
	}
	return nil
}
