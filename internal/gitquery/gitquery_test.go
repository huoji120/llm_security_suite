package gitquery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_AUTHOR_DATE=2024-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2024-01-01T00:00:00Z",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitFixture(t *testing.T) (string, string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	gitRun(t, dir, "config", "user.email", "test@example.com")
	gitRun(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "initial subject")
	first := gitRun(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "a.txt", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "second subject")
	gitRun(t, dir, "tag", "v1")
	return dir, first, gitRun(t, dir, "rev-parse", "HEAD")
}

func TestGitQueryReadOnlyActions(t *testing.T) {
	dir, first, head := gitFixture(t)
	if !Available(dir) || Available(t.TempDir()) {
		t.Fatal("git availability detection wrong")
	}
	run := func(a Args) Result {
		t.Helper()
		res, err := Run(context.Background(), dir, a)
		if err != nil {
			t.Fatalf("%+v: %v (%s)", a, err, res.Output)
		}
		return res
	}
	if res := run(Args{Action: "status"}); !strings.Contains(res.Output, "##") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "log", Limit: 10}); !strings.Contains(res.Output, "second subject") || !strings.Contains(res.Output, "initial subject") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "log", Limit: 1}); strings.Contains(res.Output, "initial subject") {
		t.Fatal("limit not applied", res)
	}
	if res := run(Args{Action: "rev_parse"}); res.Output != head {
		t.Fatal(res, head)
	}
	if res := run(Args{Action: "show", Ref: "HEAD~1"}); !strings.Contains(res.Output, "initial subject") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "show", Ref: "HEAD", Path: "a.txt"}); res.Output != "v2\n" {
		t.Fatalf("show path = %q", res.Output)
	}
	if res := run(Args{Action: "diff", Base: "HEAD~1", Head: "HEAD"}); !strings.Contains(res.Output, "+v2") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "changed_files", Base: "HEAD~1", Head: "HEAD"}); len(res.Files) != 2 || res.Files[0] != "a.txt" || res.Files[1] != "b.txt" {
		t.Fatalf("changed files = %v", res.Files)
	}
	if res := run(Args{Action: "blame", Ref: "HEAD", Path: "a.txt"}); !strings.Contains(res.Output, "v2") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "tree", Ref: "HEAD"}); !strings.Contains(res.Output, "a.txt") || !strings.Contains(res.Output, "b.txt") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "grep", Ref: "HEAD", Query: "v2"}); !strings.Contains(res.Output, "a.txt") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "branches"}); !strings.Contains(res.Output, "refs/heads/") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "tags"}); !strings.Contains(res.Output, "v1") {
		t.Fatal(res)
	}
	if res := run(Args{Action: "merge_base", Base: "HEAD~1", Head: "HEAD"}); res.Output != first {
		t.Fatal(res, first)
	}
}

func TestGitQueryValidationAndErrors(t *testing.T) {
	if _, err := Decode(`{"action":"push"}`); err == nil {
		t.Fatal("write/unknown action accepted")
	}
	if _, err := Decode(`{"action":"log","ref":"--all"}`); err == nil {
		t.Fatal("option-like ref accepted")
	}
	if _, err := Decode(`{"action":"show","path":"../secret"}`); err == nil {
		t.Fatal("escaping path accepted")
	}
	if _, err := Decode(`{"action":"show","path":".git/config"}`); err == nil {
		t.Fatal(".git path accepted")
	}
	if _, err := Decode(`{"action":"blame"}`); err == nil {
		t.Fatal("blame without path accepted")
	}
	if _, err := Decode(`{"action":"grep","query":"x","unknown":1}`); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := Decode(`{"action":"log","limit":500}`); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(`{"action":"blame","path":"a.txt","line_start":2,"line_end":1}`); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), t.TempDir(), Args{Action: "status"}); err == nil {
		t.Fatal("non-git workspace accepted")
	}
}
