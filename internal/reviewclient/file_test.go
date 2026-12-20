package reviewclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func TestClientFileTools(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nconst SecretToken = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := Client{}
	run := func(args string) map[string]any {
		raw := c.execute(context.Background(), dir, wire.RemoteCommand{ID: "1", Tool: "search_content", Arguments: []byte(args)})
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err, string(raw))
		}
		return out
	}
	out := run(`{"query":"secretToken"}`)
	if out["ok"] != true || len(out["data"].([]any)) != 1 {
		t.Fatal(out)
	}
	raw := c.execute(context.Background(), dir, wire.RemoteCommand{ID: "2", Tool: "list_files", Arguments: []byte(`{"pattern":"*.go"}`)})
	var list map[string]any
	if err := json.Unmarshal(raw, &list); err != nil || list["ok"] != true || len(list["data"].([]any)) != 1 {
		t.Fatal(list, string(raw))
	}
	raw = c.execute(context.Background(), dir, wire.RemoteCommand{ID: "3", Tool: "list_files", Arguments: []byte(`{"unknown":true}`)})
	if !strings.Contains(string(raw), "error") {
		t.Fatal(string(raw))
	}
}
