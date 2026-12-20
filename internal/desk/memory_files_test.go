package desk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code-review-agent/internal/llm"
)

func TestExternalMemoryRenameAndRestart(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	request(t, a, "memory", row{"action": "create", "path": "original", "title": "外部路径", "body": "metadata sync"}, 200)
	root := filepath.Join(dir, "work-memory")
	if err := os.Rename(filepath.Join(root, "original.md"), filepath.Join(root, "moved.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "empty.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	hits, err := a.rank("memory", "moved", 3)
	if err != nil || len(hits) != 1 || hits[0]["path"] != "moved.md" {
		t.Fatal(err, hits)
	}
	if err = os.Remove(filepath.Join(root, "moved.md")); err != nil {
		t.Fatal(err)
	}
	request(t, a, "memory", row{"action": "refresh"}, 200)
	hits, err = a.rank("memory", "metadata", 3)
	if err != nil || len(hits) != 0 {
		t.Fatal(err, hits)
	}
}

func TestMemoryFileActions(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	defer a.Close()
	activeTeam(t, a)
	op := func(v row) row { t.Helper(); return request(t, a, "memory", v, 200) }
	const original = "服务/分页.md"
	for _, bad := range []string{"../escape.md", ".trash/x.md", "a/../../bad", "D:/outside.md", "a\\..\\bad.md"} {
		request(t, a, "memory", row{"action": "create", "path": bad, "body": "text", "title": "test"}, 400)
	}
	request(t, a, "memory", row{"action": "create", "path": "danger.md", "title": "credentials", "body": "password=do-not-store-this"}, 400)
	op(row{"action": "mkdir", "path": "服务"})
	v := op(row{"action": "create", "path": original, "title": "分页", "body": "legacyCursor 旧结论"})
	if b, err := os.ReadFile(filepath.Join(dir, "work-memory", original)); err != nil || !strings.Contains(string(b), "legacyCursor") {
		t.Fatal(err)
	}
	if op(row{"action": "find", "query": "*.md"})["total"] != float64(1) || op(row{"action": "grep", "query": "legacyCursor|other"})["total"] != float64(1) {
		t.Fatal("file search")
	}
	call := func(n string, args row) llm.FunctionCall {
		return llm.FunctionCall{CallID: n, Name: "memory", Arguments: encode(args)}
	}
	for _, name := range []string{memberName(0), memberName(1)} {
		h, _, err := a.batch(context.Background(), 1, name, nil, []llm.FunctionCall{call("read", row{"action": "read", "path": original})}, false, nil, forumDelivery{})
		if err != nil || !strings.Contains(h[1].Content, memoryWarning) {
			t.Fatal(err)
		}
	}
	replace := row{"action": "replace", "path": original, "hash": v["hash"], "title": "分页", "body": "nextCursor 新结论"}
	_, _, err := a.batch(context.Background(), 1, memberName(1), nil, []llm.FunctionCall{call("replace", replace), {Name: "pin_forum", CallID: "bad", Arguments: `{"post_id":999}`}}, false, nil, forumDelivery{})
	if err == nil || op(row{"action": "read", "path": original})["hash"] != v["hash"] {
		t.Fatal("batch did not roll back")
	}
	_, _, err = a.batch(context.Background(), 1, memberName(1), nil, []llm.FunctionCall{call("correct", replace)}, false, nil, forumDelivery{})
	if err != nil {
		t.Fatal(err)
	}
	request(t, a, "memory", row{"action": "delete", "path": original, "hash": v["hash"]}, 400)
	hits, err := a.recommend(1, "nextCursor")
	if err != nil || len(hits) != 1 || hits[0]["path"] != original || !strings.Contains(hits[0]["body"].(string), "新结论") {
		t.Fatal(hits, err)
	}
	op(row{"action": "move", "path": "服务", "to": "开发/约定"})
	op(row{"action": "delete", "path": "开发"})
	hits, err = a.rank("memory", "分页", 3)
	if err != nil || len(hits) != 0 {
		t.Fatal("deleted memory ranked")
	}
	versions := op(row{"action": "trash"})["items"].([]any)
	op(row{"action": "restore", "revision": versions[0].(row)["id"]})
	if hits, err = a.rank("memory", "分页", 3); err != nil || len(hits) != 1 || hits[0]["path"] != "开发/约定/分页.md" {
		t.Fatal(hits, err)
	}
	op(row{"action": "restore", "revision": versions[1].(row)["id"], "to": "旧版.md"})
	if !strings.Contains(op(row{"action": "read", "path": "旧版.md"})["body"].(string), "旧结论") {
		t.Fatal("version restore")
	}
}
func TestModelDreamRunsAndPreservesEvidence(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	defer a.Close()
	put := func(path string, v row) row { t.Helper(); return request(t, a, path, v, 200) }
	v := put("memory", row{"action": "create", "path": "note.md", "title": "old", "body": "correct a fact"})
	var count atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body row
		json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(encode(body["input"]), memoryWarning) {
			t.Error("missing warning")
		}
		tool, args, id := "memory", row{}, "read"
		switch count.Add(1) {
		case 1:
			args = row{"action": "read", "path": "note.md"}
		case 2:
			id = "edit"
			args = row{"action": "replace", "path": "note.md", "hash": v["hash"], "title": "updated", "body": "verified"}
		default:
			id = "done"
			tool = "dream_done"
			args = row{"summary": "corrected"}
		}
		json.NewEncoder(w).Encode(row{"status": "completed", "output": []row{{"type": "function_call", "name": tool, "call_id": id, "arguments": encode(args)}}})
	}))
	defer provider.Close()
	put("models", row{"model": "test", "name": "test", "key": "fixture", "protocol": "responses", "endpoint": provider.URL})
	put("dream/settings", row{"model_id": 1})
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("dream never finished")
		case <-tick.C:
		}
		runs := request(t, a, "dream/settings", nil, 200)["runs"].([]any)
		if len(runs) == 0 || runs[0].(row)["status"] == "running" {
			continue
		}
		if runs[0].(row)["status"] != "completed" || count.Load() != 3 {
			t.Fatal(runs, count.Load())
		}
		break
	}
	if put("memory", row{"action": "read", "path": "note.md"})["body"] != "verified" {
		t.Fatal("automatic update failed")
	}
	put("dream/settings", row{"model_id": 0})
	item := put("memory", row{"action": "trash"})["items"].([]any)[0].(row)
	put("memory", row{"action": "restore", "revision": item["id"], "hash": item["hash"]})
	if put("memory", row{"action": "read", "path": "note.md"})["hash"] != v["hash"] {
		t.Fatal("failed restore")
	}
}
