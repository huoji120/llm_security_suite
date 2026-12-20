package desk

import (
	"fmt"
	"testing"
)

func TestModelImportDefaults(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	p, err := a.policy()
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		model, endpoint, effort string
		window, threshold       int
	}{
		{"regular", "https://example.test/v1", "minimal", 512000, 409600},
		{"org/DeepSeek-V3", "https://example.test/v1", "low", 1048576, 838860},
		{"alias", "https://api.deepseek.com/v1", "medium", 1048576, 838860},
		{"demo", "https://notdeepseek.com/v1", "high", 512000, 409600},
		{"deepseek-reasoner", "https://example.test/v1", "xhigh", 1048576, 838860},
		{"demo", "https://example.test/v1", "max", 512000, 409600},
	} {
		v := request(t, a, "models", row{"name": fmt.Sprint(i), "model": tc.model, "endpoint": tc.endpoint, "protocol": "responses", "key": "fixture", "effort": tc.effort}, 200)
		model := request(t, a, "state", nil, 200)["models"].([]any)[0].(row)
		if model["max_output_tokens"] != float64(32768) || model["max_context_tokens"] != float64(tc.window) || p.threshold(tc.window) != tc.threshold || model["temperature"] != float64(1) || model["effort"] != tc.effort {
			t.Fatal(model)
		}
		path := fmt.Sprintf("models/%.0f/parameters", v["id"])
		request(t, a, path, row{"max_context_tokens": 65537, "max_output_tokens": 8192, "temperature": 0, "effort": "min"}, 200)
		m := request(t, a, "state", nil, 200)["models"].([]any)[0].(row)
		if m["max_context_tokens"] != float64(65537) || m["max_output_tokens"] != float64(8192) || p.threshold(65537) != 52429 || m["temperature"] != float64(0) || m["effort"] != "minimal" {
			t.Fatal(m)
		}
		if got := modelInfo(row{"id": tc.model, "reasoning_effort": tc.effort}); got.Effort != tc.effort {
			t.Fatal(got)
		}
	}
	request(t, a, "models", row{"name": "chat", "model": "test", "endpoint": "https://example.test", "protocol": "chat", "key": "fixture", "max_context_tokens": 8192}, 200)
	m := request(t, a, "state", nil, 200)["models"].([]any)[0].(row)
	if m["effort"] != "high" || m["compact_threshold"] != nil || m["max_output_tokens"] != float64(8192) {
		t.Fatal(m)
	}
	request(t, a, "models/1/parameters", row{"effort": "unknown"}, 400)
}
