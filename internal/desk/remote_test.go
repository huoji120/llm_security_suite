package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"code-review-agent/internal/llm"
	"code-review-agent/internal/reviewclient"
	wire "code-review-agent/internal/reviewwire"
)

func TestRemoteReadPythonAndBuffer(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			a := workspace(t, t.TempDir())
			defer a.Close()
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "sample.py"), []byte("only-client-source\n"), 0600)
			os.WriteFile(filepath.Join(dir, "second.txt"), []byte("second-client-source\n"), 0600)
			request(t, a, "clients", row{"password": "remote-fixture"}, 200)
			n := 0
			var bufferID string
			var toolID float64
			outputs := map[string]row{}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b row
				json.NewDecoder(r.Body).Decode(&b)
				n++
				history := b["input"].([]any)
				input := encode(history)
				if b["parallel_tool_calls"] != true {
					t.Error("multiple tools disabled")
				}
				if n > 6 {
					pauseAfterReport(t, a)
					return
				}
				if stream && n > 1 {
					if b["previous_response_id"] != fmt.Sprintf("r%d", n-1) {
						t.Error("tool library change reset the response chain")
					}
				} else if b["previous_response_id"] != nil {
					t.Error("unexpected continuation")
				}
				for _, entry := range history {
					m := entry.(row)
					if m["type"] == "function_call_output" {
						var v row
						json.Unmarshal([]byte(m["output"].(string)), &v)
						outputs[m["call_id"].(string)] = v
					}
				}
				call := func(id, name string, args row) row {
					return row{"type": "function_call", "call_id": id, "name": name, "arguments": encode(args)}
				}
				var calls []row
				switch n {
				case 1:
					if strings.Contains(input, "only-client-source") || strings.Contains(input, "second-client-source") {
						t.Error("uploaded source eagerly")
					}
					calls = []row{call("read", "read", row{"paths": []string{"sample.py:1:raw", "second.txt:1:raw"}}), call("save", "save_python", row{"name": "repeat", "description": "client test", "code": "from pathlib import Path\nprint(Path('sample.py').read_text())\nprint('多字节片段'*5000+'end-marker')", "parameters": row{"type": "object", "properties": row{}}})}
				case 2:
					if !strings.Contains(input, "only-client-source") || !strings.Contains(input, "second-client-source") {
						t.Error("missing requested read results")
					}
					toolID = outputs["save"]["id"].(float64)
					if strings.Contains(encode(b["tools"]), "py_repeat") {
						t.Error("dynamic tool leaked into native list")
					}
					calls = []row{call("run", "use_python_tool", row{"tool_id": toolID}), call("lookup", "list_python_tools", row{"query": "repeat"})}
				case 3:
					bufferID = outputs["run"]["buffer_id"].(string)
					if outputs["run"]["eof"] != false {
						t.Error("missing buffer")
					}
					calls = []row{call("search", "read_buffer", row{"buffer_id": bufferID, "query": "end-marker"})}
				case 4:
					matches := outputs["search"]["matches"].([]any)
					if len(matches) != 1 {
						t.Fatal("buffer search missing marker")
					}
					calls = []row{call("page", "read_buffer", row{"buffer_id": bufferID, "offset": matches[0].(row)["offset"], "limit": 1000})}
				case 5:
					if !strings.Contains(outputs["page"]["content"].(string), "end-marker") {
						t.Error("wrong buffer page")
					}
					calls = []row{call("finish", "submit_review", row{"title": "verified", "body": "remote evidence"})}
				case 6:
					calls = []row{call("final", "submit_review", row{"title": "summary", "body": "done"})}
				default:
					t.Error("unexpected call", n)
				}
				result := row{"status": "completed", "id": fmt.Sprintf("r%d", n), "output": calls, "usage": row{"input_tokens": 100, "output_tokens": 25}}
				if stream {
					fmt.Fprintf(w, "data: %s\n\n", encode(row{"type": "response.completed", "response": result}))
				} else {
					json.NewEncoder(w).Encode(result)
				}
			}))
			defer provider.Close()
			request(t, a, "models", row{"name": "remote", "model": "demo", "endpoint": provider.URL, "protocol": "responses", "stream": stream, "continuation": stream, "key": "fixture"}, 200)
			worker := httptest.NewServer(a.WorkerHandler())
			defer worker.Close()
			py, err := exec.LookPath("python")
			if err != nil {
				py, err = exec.LookPath("python3")
			}
			if err != nil {
				t.Fatal("Python required", err)
			}
			c, err := reviewclient.New(reviewclient.Config{Server: worker.URL, Password: "remote-fixture", Python: py, Name: "local", Projects: []reviewclient.Project{{Source: wire.Source{Name: "src", Type: "local"}, Path: dir}}}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = c.Cycle(context.Background()); err != nil {
				t.Fatal(err)
			}
			request(t, a, "projects", row{"client_id": 1, "name": "test", "source": "src", "source_type": "local", "team": row{"model_id": 1, "agents": 1}}, 200)
			request(t, a, "tasks", row{"project_id": 1, "module": "review", "kind": "snapshot", "minutes": 0, "tokens": 0, "infinite": true}, 200)
			_ = c.Cycle(context.Background())
			doc := request(t, a, "tasks/1", nil, 200)
			if n != 7 || doc["task"].([]any)[0].(row)["state"] != "paused" {
				t.Fatal(n, doc)
			}
			tools := request(t, a, "python-tools", nil, 200)["tools"].([]any)
			if len(tools) != 1 || tools[0].(row)["id"] != toolID {
				t.Fatal("global saved tool missing")
			}
			var saved string
			if err := a.db.QueryRow(`SELECT result FROM remote_actions WHERE task_id=1 AND call_id='run'`).Scan(&saved); err != nil || !strings.Contains(saved, "output_unavailable") || strings.Contains(saved, "end-marker") {
				t.Fatal("persisted full long output", err)
			}
			request(t, a, "python-tools/delete", row{"id": toolID, "revision": 1}, 200)
		})
	}
}
func TestToolBuffer32KiBBoundary(t *testing.T) {
	var session conversation
	for _, size := range []int{8104, 11349, 17300, 28155, 32767, 32768} {
		body := strings.Repeat("x", size)
		if session.bound("python", body) != body || journalOutput(body) != body || len(session.buffers) != 0 {
			t.Fatalf("unnecessary buffer for %d bytes", size)
		}
	}
	var first row
	if err := json.Unmarshal([]byte(session.bound("read", strings.Repeat("x", 32769))), &first); err != nil {
		t.Fatal(err)
	}
	if len(first["preview"].(string)) != 32768 || first["next_offset"] != float64(32768) {
		t.Fatal("incorrect first page")
	}
	end := session.readBuffer(bufferArgs{ID: first["buffer_id"].(string), Offset: 32768})
	if end["content"] != "x" || end["eof"] != true {
		t.Fatal("lost final byte")
	}
	source := strings.Repeat("A", 32767) + "甲" + strings.Repeat("B", 32765) + "尾"
	if err := json.Unmarshal([]byte(session.bound("python", source)), &first); err != nil {
		t.Fatal(err)
	}
	id := first["buffer_id"].(string)
	middle := session.readBuffer(bufferArgs{ID: id, Offset: int(first["next_offset"].(float64))})
	if len(middle["content"].(string)) != 32768 || middle["eof"] != false {
		t.Fatal("incorrect default page")
	}
	last := session.readBuffer(bufferArgs{ID: id, Offset: middle["next_offset"].(int), Limit: 1})
	if first["preview"].(string)+middle["content"].(string)+last["content"].(string) != source || last["eof"] != true {
		t.Fatal("UTF-8 page split or stalled")
	}
	for _, n := range []int{32768, 32769} {
		_, ok := validateBatch(nil, []llm.FunctionCall{{CallID: "test", Name: "read_buffer", Arguments: encode(row{"buffer_id": id, "limit": n})}}, false, nil)
		if ok != (n == 32768) {
			t.Fatal("invalid read_buffer limit", n)
		}
	}
}
func TestToolBufferIsolationAndExpiration(t *testing.T) {
	var a, b conversation
	var first row
	json.Unmarshal([]byte(a.bound("python", strings.Repeat("示例", 6000))), &first)
	id := first["buffer_id"].(string)
	if b.readBuffer(bufferArgs{ID: id})["error"] == nil {
		t.Fatal("cross-agent buffer")
	}
	out := a.readBuffer(bufferArgs{ID: id, Offset: 1, Limit: 11})
	if strings.Contains(out["content"].(string), "�") {
		t.Fatal("split UTF-8")
	}
	for range 4 {
		a.bound("read", strings.Repeat("a", wire.MaxToolOutput+1))
	}
	if a.readBuffer(bufferArgs{ID: id})["error"] == nil {
		t.Fatal("buffer did not expire")
	}
}
