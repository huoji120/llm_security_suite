package desk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

func TestGlobalPythonToolsAndFrozenExecution(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	for i := range 35 {
		request(t, a, "python-tools", row{"name": fmt.Sprintf("helper_%02d", i), "description": "global", "code": "print('version-one')"}, 200)
	}
	pages := request(t, a, "python-tools", nil, 200)
	if len(pages["tools"].([]any)) != 20 || pages["more"] != true {
		t.Fatal("pagination")
	}
	if len(request(t, a, "python-tools?page=1", nil, 200)["tools"].([]any)) != 15 {
		t.Fatal("storage capped")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := &reviewRun{ctx: ctx, task: 1, remote: &remoteQueue{pending: map[string]*remoteWork{}}}
	call := llm.FunctionCall{CallID: "one", Name: "use_python_tool", Arguments: `{"tool_id":1}`}
	type outcome struct {
		value string
		err   error
	}
	result := make(chan outcome, 1)
	go func() { v, e := a.remoteCall(run, "主 Agent", call); result <- outcome{v, e} }()
	var command *wire.RemoteCommand
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
loop:
	for {
		select {
		case <-deadline.C:
			t.Fatal("tool not queued")
		case <-tick.C:
			var err error
			command, err = run.remote.poll(nil)
			if err != nil {
				t.Fatal(err)
			}
			if command != nil {
				break loop
			}
		}
	}
	request(t, a, "python-tools", row{"id": 1, "revision": 1, "name": "helper_00", "description": "updated", "code": "print('version-two')"}, 200)
	var py wire.PythonArgs
	json.Unmarshal(command.Arguments, &py)
	if !strings.Contains(py.Code, "version-one") {
		t.Fatal("in-flight code changed")
	}
	run.remote.poll(&wire.RemoteResult{ID: command.ID, Output: json.RawMessage(`{"output":"version-one","exit_code":0}`)})
	done := <-result
	if done.err != nil || !strings.Contains(done.value, `"tool_revision":1`) {
		t.Fatal(done)
	}
	if value, e := a.remoteCall(run, "主 Agent", call); e != nil || value != done.value {
		t.Fatal("replayed completed action", e)
	}
	request(t, a, "python-tools", row{"id": 1, "revision": 1, "name": "helper_00", "description": "stale", "code": "pass"}, 400)
	request(t, a, "python-tools/delete", row{"id": 1, "revision": 2}, 200)
	call.CallID = "deleted"
	if v, e := a.remoteCall(run, "主 Agent", call); e != nil || !strings.Contains(v, "已删除") {
		t.Fatal(v, e)
	}
	if _, err := a.db.Exec(`INSERT INTO remote_actions(task_id,author,call_id,digest,status) VALUES(1,'主 Agent','unknown',?,'sent')`, digestBytes([]byte("use_python_tool\n"+call.Arguments))); err != nil {
		t.Fatal(err)
	}
	call.CallID = "unknown"
	if v, e := a.remoteCall(run, "主 Agent", call); e != nil || !strings.Contains(v, "不会自动重复") {
		t.Fatal(v, e)
	}
}
