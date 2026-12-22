// Package repository reads committed source without checking it out or executing project code.
package repository

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var branchName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._/-]{0,199}$`)
var Commit = regexp.MustCompile(`^[0-9a-f]{40}$`)

func Valid(source, branch string) bool {
	if !branchName.MatchString(branch) || strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") || strings.Contains(branch, "/.") || strings.HasSuffix(branch, ".lock") {
		return false
	}
	if filepath.IsAbs(source) {
		info, err := os.Stat(source)
		return err == nil && info.IsDir() && !strings.HasPrefix(source, `\\`)
	}
	u, err := url.Parse(source)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Path != ""
}

type Repo struct{ Dir, Source, Branch string }

const maxBytes = 8 << 20

var ErrLimit = errors.New("变更或快照超过读取上限，请改用更小的提交")
var ErrGit = errors.New("Git 操作失败，请检查仓库地址、分支及凭据")

func (g Repo) run(ctx context.Context, limit int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	proto := "https"
	if filepath.IsAbs(g.Source) {
		proto = "file"
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + filepath.Join(g.Dir, "disabled-hooks"), "-c", "http.followRedirects=false", "-c", "gc.auto=0"}, args...)...)
	cmd.Dir = g.Dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_ALLOW_PROTOCOL="+proto)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, ErrGit
	}
	b, err := io.ReadAll(io.LimitReader(stdout, int64(limit)+1))
	if len(b) > limit || err != nil {
		cancel()
		stdout.Close()
	}
	wait := cmd.Wait()
	if len(b) > limit {
		return nil, ErrLimit
	}
	if wait != nil || err != nil {
		return nil, ErrGit
	}
	return b, nil
}
func (g Repo) Fetch(ctx context.Context) (string, error) {
	if err := os.MkdirAll(g.Dir, 0700); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(g.Dir, "HEAD")); errors.Is(err, os.ErrNotExist) {
		if _, err = g.run(ctx, 4096, "init", "--bare", "--quiet"); err != nil {
			return "", err
		}
	}
	if _, err := g.run(ctx, 4096, "fetch", "--no-tags", "--no-recurse-submodules", "--update-shallow", "--quiet", "--", g.Source, "+refs/heads/"+g.Branch+":refs/heads/review"); err != nil {
		return "", err
	}
	out, err := g.run(ctx, 128, "rev-parse", "refs/heads/review")
	return strings.TrimSpace(string(out)), err
}
func (g Repo) check(ctx context.Context, sha, tip string) error {
	if !Commit.MatchString(sha) || !Commit.MatchString(tip) {
		return errors.New("需要完整的 40 位提交 SHA")
	}
	if _, err := g.run(ctx, 128, "merge-base", "--is-ancestor", sha, tip); err != nil {
		return errors.New("提交不在指定分支历史中")
	}
	return nil
}
func (g Repo) Since(ctx context.Context, cursor, tip string) ([]string, error) {
	if cursor == "" {
		return []string{tip}, nil
	}
	if cursor == tip {
		return nil, nil
	}
	if err := g.check(ctx, cursor, tip); err != nil {
		return nil, err
	}
	b, err := g.run(ctx, 41*1000, "rev-list", "--reverse", "--topo-order", cursor+".."+tip)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(b)), nil
}

// Checkout is local to the client. Python and reads operate on this detached
// checkout; neither an archive nor the source contents are sent at startup.
func (g Repo) Checkout(ctx context.Context, sha, tip string) (string, func(), error) {
	if err := g.check(ctx, sha, tip); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(g.Dir), "review-checkout-")
	if err != nil {
		return "", nil, err
	}
	if _, err = g.run(ctx, 4096, "worktree", "add", "--detach", "--force", dir, sha); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	cleanup := func() {
		end, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, _ = g.run(end, 4096, "worktree", "remove", "--force", dir)
		os.RemoveAll(dir)
	}
	return dir, cleanup, nil
}
func (g Repo) Changes(ctx context.Context, sha string) (string, error) {
	b, err := g.run(ctx, 32<<10, "show", "--format=", "--name-status", "--no-renames", "--no-ext-diff", "--no-textconv", "--root", sha, "--")
	return string(b), err
}
