package repository

import (
	"context"
	"net/url"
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
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestFetchFromShallowSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	src := t.TempDir()
	gitRun(t, src, "init", "--quiet", "-b", "review")
	gitRun(t, src, "config", "user.email", "test@example.com")
	gitRun(t, src, "config", "user.name", "test")
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		gitRun(t, src, "add", name)
		gitRun(t, src, "commit", "--quiet", "-m", name)
	}
	tip := gitRun(t, src, "rev-parse", "HEAD")

	shallow := t.TempDir()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(src)}
	gitRun(t, shallow, "clone", "--quiet", "--depth", "1", "--branch", "review", u.String(), ".")
	if _, err := os.Stat(filepath.Join(shallow, ".git", "shallow")); err != nil {
		t.Fatalf("clone is not shallow: %v", err)
	}

	cache := filepath.Join(t.TempDir(), "cache.git")
	g := Repo{Dir: cache, Source: shallow, Branch: "review"}
	got, err := g.Fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch from shallow source failed: %v", err)
	}
	if got != tip {
		t.Fatalf("fetch tip = %q, want %q", got, tip)
	}
}
