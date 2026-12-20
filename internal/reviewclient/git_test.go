package reviewclient

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func TestClientGitInspect(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "x.txt")
	run("commit", "-q", "-m", "first commit")
	c := Client{}
	raw := c.execute(context.Background(), dir, wire.RemoteCommand{ID: "1", Tool: "git_inspect", Arguments: []byte(`{"action":"log","limit":5}`)})
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err, string(raw))
	}
	if out["ok"] != true || !strings.Contains(out["output"].(string), "first commit") {
		t.Fatal(out)
	}
	raw = c.execute(context.Background(), dir, wire.RemoteCommand{ID: "2", Tool: "git_inspect", Arguments: []byte(`{"action":"push"}`)})
	out = nil
	if err := json.Unmarshal(raw, &out); err != nil || out["error"] == nil {
		t.Fatal(out, string(raw))
	}
}
