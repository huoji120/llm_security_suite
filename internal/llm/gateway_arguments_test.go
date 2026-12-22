package llm

import (
	"encoding/json"
	"testing"
)

func TestUnwrapGatewayToolArgumentsRecoversWrappedObjects(t *testing.T) {
	schemas := map[string]json.RawMessage{
		"no_args": json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		"message": json.RawMessage(`{"type":"object","properties":{"message":{"type":"string"}},"required":["message"],"additionalProperties":false}`),
	}
	for _, tc := range []struct {
		name string
		tool string
		raw  string
		want string
	}{
		{"direct empty", "no_args", `{}`, `{}`},
		{"null", "no_args", `null`, `{}`},
		{"empty string", "no_args", ``, `{}`},
		{"unparsed marker", "no_args", `{"__unparsedToolInput":"{}"}`, `{}`},
		{"unparsed nested raw", "no_args", `{"__unparsedToolInput":"{\"raw\":\"{}\",\"name\":\"no_args\"}"}`, `{}`},
		{"placeholder value", "no_args", `{"placeholder":"placeholder"}`, `{}`},
		{"function id", "no_args", `{"function_id":"connection_test"}`, `{}`},
		{"schema echo", "no_args", `{"type":"object","properties":"{}","additionalProperties":"false"}`, `{}`},
		{"multiple empty wrappers", "no_args", `{"additionalProperties":"{}","parameters":"{}"}`, `{}`},
		{"marker holds real args", "message", `{"arguments":"{\"message\":\"hi\"}"}`, `{"message":"hi"}`},
		{"mcp wrapper holds real args", "message", `{"mcp":"{\"message\":\"hi\"}"}`, `{"message":"hi"}`},
		{"wrapper plus function id", "message", `{"function_id":"send_message","arguments":"{\"message\":\"hi\"}"}`, `{"message":"hi"}`},
		{"schema echo carries args", "message", `{"type":"object","properties":{"message":"hi"}}`, `{"message":"hi"}`},
		{"drop gateway noise", "message", `{"message":"hi","function_id":"send_message"}`, `{"message":"hi"}`},
		{"string object property preserved", "message", `{"message":"{\"x\":1}"}`, `{"message":"{\"x\":1}"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := unwrapGatewayToolArgumentsFor(tc.tool, tc.raw, schemas)
			if got != tc.want {
				t.Fatalf("unwrap(%s)=%q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
