package desk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelProbe(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect or overrode saved endpoint") }))
	defer downstream.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b row
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture-secret" {
			t.Error("incorrect credential")
		}
		switch b["model"] {
		case "denied":
			w.WriteHeader(401)
			fmt.Fprint(w, "fixture-secret")
			return
		case "redirect":
			http.Redirect(w, r, downstream.URL, 307)
			return
		case "no-call":
			fmt.Fprint(w, `{"status":"completed","output":[]}`)
			return
		case "demo":
		default:
			t.Error("unexpected model")
			return
		}
		if b["temperature"] != float64(0) || b["top_p"] != 0.7 || b["parallel_tool_calls"] != true || !strings.Contains(encode(b["tools"]), "connection_test") || strings.Contains(encode(b), "submit_review") {
			t.Error("not using requested settings or synthetic tool")
		}
		stream := b["stream"] == true
		switch r.URL.Path {
		case "/v1/responses":
			if b["max_output_tokens"] != float64(512) || b["reasoning"].(row)["effort"] != "low" {
				t.Error("wrong responses params")
			}
			res := row{"status": "completed", "usage": row{"input_tokens": 40, "output_tokens": 15}, "output": []row{{"type": "function_call", "name": "connection_test", "call_id": "p", "arguments": "{}"}}}
			if stream {
				fmt.Fprintf(w, "data: %s\n\n", encode(row{"type": "response.completed", "response": res}))
			} else {
				json.NewEncoder(w).Encode(res)
			}
		case "/v1/chat/completions":
			if b["max_tokens"] != float64(120) || b["reasoning_effort"] != "low" {
				t.Error("wrong chat params")
			}
			field := "message"
			if stream {
				field = "delta"
			}
			msg := row{"tool_calls": []row{{"index": 0, "id": "p", "type": "function", "function": row{"name": "connection_test", "arguments": "{}"}}}}
			res := row{"choices": []row{{"index": 0, field: msg, "finish_reason": "tool_calls"}}, "usage": row{"prompt_tokens": 40, "completion_tokens": 15}}
			if stream {
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", encode(res))
			} else {
				json.NewEncoder(w).Encode(res)
			}
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer upstream.Close()
	draft := row{"endpoint": upstream.URL + "/v1/responses", "key": "fixture-secret", "effort": "low", "temperature": 0, "top_p": 0.7, "model": "demo"}
	for _, protocol := range []string{"chat", "responses"} {
		draft["protocol"] = protocol
		draft["max_output_tokens"] = 120
		if protocol == "responses" {
			draft["max_output_tokens"] = 8192
		}
		for _, stream := range []bool{true, false} {
			draft["stream"] = stream
			v := request(t, a, "models/test", draft, 200)
			if v["tokens"] != float64(55) || v["estimated"] != false || v["elapsed_ms"] == nil {
				t.Fatal(v)
			}
		}
	}
	for _, id := range []string{"denied", "redirect", "no-call"} {
		draft["model"] = id
		v := request(t, a, "models/test", draft, 400)
		if strings.Contains(encode(v), "fixture-secret") {
			t.Fatal("upstream leaked")
		}
	}
	if len(request(t, a, "state", nil, 200)["models"].([]any)) != 0 {
		t.Fatal("test saved model")
	}
	draft["name"] = "test"
	draft["model"] = "demo"
	request(t, a, "models", draft, 200)
	delete(draft, "name")
	draft["saved_id"] = 1
	draft["endpoint"] = downstream.URL
	draft["model"] = "denied"
	draft["key"] = "incorrect"
	request(t, a, "models/test", draft, 200)
}
