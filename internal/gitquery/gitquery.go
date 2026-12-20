// Package gitquery implements read-only Git inspection for a client workspace.
// It never exposes checkout/reset/commit/push or arbitrary git arguments.
package gitquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Args struct {
	Action    string `json:"action,omitempty"`
	Base      string `json:"base,omitempty"`
	Head      string `json:"head,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Path      string `json:"path,omitempty"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Skip      int    `json:"skip,omitempty"`
	Author    string `json:"author,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	Query     string `json:"query,omitempty"`
	Search    string `json:"search,omitempty"`
	All       bool   `json:"all,omitempty"`
	Follow    bool   `json:"follow,omitempty"`
	Patch     bool   `json:"patch,omitempty"`
	Context   int    `json:"context,omitempty"`
	Staged    bool   `json:"staged,omitempty"`
	Unstaged  bool   `json:"unstaged,omitempty"`
	prepared  bool
}

type Result struct {
	Action    string   `json:"action"`
	Command   []string `json:"command,omitempty"`
	Files     []string `json:"files,omitempty"`
	Output    string   `json:"output,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

var gitRefRe = regexp.MustCompile(`^[A-Za-z0-9._/@{}^~+-]+$`)

const outputLimit = 256 << 10

// Decode parses strict JSON arguments and validates/normalizes them.
func Decode(raw string) (Args, error) {
	var a Args
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil {
		return a, errors.New("git_inspect 参数必须是完整 JSON 对象")
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return a, errors.New("git_inspect 参数包含多余内容")
	}
	if err := a.Prepare(); err != nil {
		return a, err
	}
	return a, nil
}

func (a *Args) Prepare() error {
	if a.prepared {
		return nil
	}
	if err := a.validate(); err != nil {
		return err
	}
	a.normalize()
	a.prepared = true
	return nil
}

func (a *Args) normalize() {
	a.Action = strings.ToLower(strings.TrimSpace(a.Action))
	if a.Action == "" {
		a.Action = "status"
	}
	if a.Limit <= 0 {
		a.Limit = 50
	}
	if a.Limit > 200 {
		a.Limit = 200
	}
	if a.Context < 0 {
		a.Context = 0
	}
	a.Base = strings.TrimSpace(a.Base)
	a.Head = strings.TrimSpace(a.Head)
	a.Ref = strings.TrimSpace(a.Ref)
	a.Commit = strings.TrimSpace(a.Commit)
	if a.Ref == "" {
		a.Ref = a.Commit
	}
	if a.Ref == "" {
		a.Ref = "HEAD"
	}
	if a.Head == "" {
		a.Head = "HEAD"
	}
}

func (a Args) validate() error {
	action := strings.ToLower(strings.TrimSpace(a.Action))
	if action == "" {
		action = "status"
	}
	if err := validAction(action); err != nil {
		return err
	}
	allows := func(field string, supplied bool, actions ...string) error {
		if !supplied {
			return nil
		}
		for _, allowed := range actions {
			if action == allowed {
				return nil
			}
		}
		return fmt.Errorf("%s 不适用于 action=%s", field, action)
	}
	checks := []struct {
		field    string
		supplied bool
		actions  []string
	}{
		{"ref/commit", a.Ref != "" || a.Commit != "", []string{"log", "show", "blame", "tree", "grep", "rev_parse"}},
		{"base/head", a.Base != "" || a.Head != "", []string{"log", "diff", "changed_files", "merge_base"}},
		{"path", a.Path != "", []string{"status", "changed_files", "diff", "log", "show", "blame", "tree", "grep"}},
		{"limit/skip", a.Limit != 0 || a.Skip != 0, []string{"log"}},
		{"author/since/until/search", a.Author != "" || a.Since != "" || a.Until != "" || a.Search != "", []string{"log"}},
		{"query", a.Query != "", []string{"log", "grep"}},
		{"all", a.All, []string{"log", "branches"}},
		{"follow", a.Follow, []string{"log"}},
		{"patch", a.Patch, []string{"log", "show"}},
		{"context", a.Context != 0, []string{"diff", "log", "show"}},
		{"staged/unstaged", a.Staged || a.Unstaged, []string{"diff", "changed_files"}},
		{"line_start/line_end", a.LineStart != 0 || a.LineEnd != 0, []string{"blame"}},
	}
	for _, c := range checks {
		if err := allows(c.field, c.supplied, c.actions...); err != nil {
			return err
		}
	}
	if a.Skip < 0 {
		return errors.New("skip 不能为负数")
	}
	if a.Context != 0 && (action == "log" || action == "show") && !a.Patch {
		return fmt.Errorf("%s 的 context 需要 patch=true", action)
	}
	if a.Ref != "" && a.Commit != "" && strings.TrimSpace(a.Ref) != strings.TrimSpace(a.Commit) {
		return errors.New("ref 与 commit 同时提供时必须一致")
	}
	if action == "log" && a.Head != "" && a.Base == "" {
		return errors.New("log 使用 head 时必须同时提供 base")
	}
	if action == "log" {
		if a.Base != "" && (a.Ref != "" || a.Commit != "") {
			return errors.New("log 不能同时使用 ref/commit 与 base/head")
		}
		if a.All && (a.Follow || a.Ref != "" || a.Commit != "" || a.Base != "" || a.Head != "") {
			return errors.New("log all 不能与 follow 或 ref/base/head 同时使用")
		}
		if a.Follow && (a.Path == "" || a.Path == ".") {
			return errors.New("follow 需要单个文件 path")
		}
	}
	if action == "show" && a.Patch && a.Path != "" {
		return errors.New("show 指定 path 读取历史文件时不能同时 patch=true")
	}
	if action == "grep" && a.Query == "" {
		return errors.New("grep 需要非空 query")
	}
	if action == "merge_base" && a.Base == "" {
		return errors.New("merge_base 需要 base")
	}
	if action == "blame" && (strings.TrimSpace(a.Path) == "" || strings.TrimSpace(a.Path) == ".") {
		return errors.New("blame 需要文件 path")
	}
	if a.LineStart < 0 || a.LineEnd < 0 || a.LineEnd > 0 && a.LineStart == 0 {
		return errors.New("blame 行范围需要 line_start>0 且 line_end>=0")
	}
	for _, value := range []string{a.Author, a.Since, a.Until, a.Query, a.Search} {
		if strings.ContainsRune(value, '\x00') {
			return errors.New("git 查询字段不能包含 NUL")
		}
	}
	for _, ref := range []string{a.Ref, a.Commit, a.Base, a.Head} {
		if ref == "" {
			continue
		}
		if err := validateRef(ref); err != nil {
			return err
		}
	}
	if _, err := cleanRelPath(a.Path, false); err != nil {
		return err
	}
	return nil
}

func validAction(action string) error {
	switch action {
	case "status", "changed_files", "diff", "log", "show", "blame", "branches", "tags", "tree", "grep", "rev_parse", "merge_base":
		return nil
	}
	return fmt.Errorf("不支持的 git action: %s", action)
}

func validateRef(ref string) error {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\r\n") || !gitRefRe.MatchString(ref) {
		return fmt.Errorf("无效的 Git 引用: %q", ref)
	}
	return nil
}

// cleanRelPath rejects escapes, absolute paths and ambiguous control paths.
func cleanRelPath(input string, allowEmpty bool) (string, error) {
	if strings.TrimSpace(input) == "" {
		if allowEmpty {
			return "", nil
		}
		return "", nil
	}
	if strings.ContainsRune(input, '\x00') {
		return "", errors.New("路径包含 NUL")
	}
	p := strings.ReplaceAll(input, "\\", "/")
	if strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':') || strings.HasPrefix(p, "~") {
		return "", errors.New("Git 路径必须是工作区相对路径")
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("Git 路径不能越出工作区")
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".git" {
			return "", errors.New("Git 路径不能指向 .git 内部")
		}
	}
	return clean, nil
}

// Available reports whether git exists and workspace is inside a work tree.
func Available(workspace string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = workspace
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_GLOB_PATHSPECS=0",
		"GIT_NOGLOB_PATHSPECS=0",
		"GIT_ICASE_PATHSPECS=0",
	)
}

type limitedBuffer struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	room := outputLimit - len(b.data)
	if n > room {
		b.truncated = true
	}
	b.data = append(b.data, p[:min(n, room)]...)
	return n, nil
}

type runner struct {
	ctx       context.Context
	dir       string
	truncated bool
}

func (r *runner) git(args ...string) (string, error) {
	if r.ctx.Err() != nil {
		return "", context.Cause(r.ctx)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", errors.New("Git 不可用：客户端未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	full := append([]string{
		"--no-optional-locks", "--literal-pathspecs",
		"-c", "core.quotepath=false", "-c", "core.fsmonitor=false", "-c", "color.ui=false",
		"-c", "diff.submodule=short", "-c", "log.showSignature=false", "-c", "log.follow=false",
		"--no-pager",
	}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = r.dir
	cmd.Env = gitEnv()
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if out.truncated {
		r.truncated = true
	}
	if ctx.Err() == context.DeadlineExceeded && r.ctx.Err() == nil {
		return strings.ToValidUTF8(string(out.data), "�"), errors.New("Git 查询超时（10 秒）")
	}
	if err != nil {
		text := strings.ToValidUTF8(string(out.data), "�")
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 && len(args) > 0 && args[0] == "grep" && strings.TrimSpace(text) == "" {
			return "", nil
		}
		if strings.TrimSpace(text) != "" {
			return strings.TrimRight(text, "\r\n"), fmt.Errorf("%s", clipText(text, 2000))
		}
		return "", fmt.Errorf("Git 命令失败：%v", err)
	}
	text := strings.ToValidUTF8(string(out.data), "�")
	if len(args) > 0 && args[0] == "cat-file" {
		return text, nil
	}
	return strings.TrimRight(text, "\r\n"), nil
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (r *runner) commitRef(ref string) (string, error) {
	if err := validateRef(ref); err != nil {
		return "", err
	}
	out, err := r.git("rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(out), "\n"); line != "" {
		return line, nil
	}
	return "", fmt.Errorf("无法解析 Git 引用: %s", ref)
}

func (r *runner) prefix() (string, error) {
	out, err := r.git("rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.ReplaceAll(out, "\\", "/")), nil
}

// Run executes one validated read-only Git inspection in workspace.
func Run(ctx context.Context, workspace string, args Args) (Result, error) {
	if err := args.Prepare(); err != nil {
		return Result{}, err
	}
	r := &runner{ctx: ctx, dir: workspace}
	if !Available(workspace) {
		return Result{Action: args.Action}, errors.New("Git 不可用：当前工作区不是 Git 仓库或未找到 git")
	}
	commandArgs, repoPath, err := r.commandArgs(args)
	res := Result{Action: args.Action}
	if len(commandArgs) > 0 {
		res.Command = append([]string{"git"}, commandArgs...)
	}
	if err != nil {
		return res, err
	}
	output, err := r.git(commandArgs...)
	res.Truncated = r.truncated
	if err != nil {
		res.Output = output
		return res, err
	}
	if args.Action == "changed_files" {
		res.Files = parseChangedFiles(output, hasArg(commandArgs, "--name-only"))
		return res, nil
	}
	if args.Action == "show" && args.Path != "" && repoPath != "" {
		res.Output = output
		return res, nil
	}
	res.Output = output
	return res, nil
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func parseChangedFiles(output string, nameOnly bool) []string {
	var files []string
	for _, raw := range strings.Split(strings.TrimRight(output, "\r\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		if nameOnly {
			files = append(files, path.Clean(strings.TrimSpace(strings.ReplaceAll(line, "\\", "/"))))
			continue
		}
		if len(line) <= 3 {
			continue
		}
		p := strings.TrimSpace(line[3:])
		if i := strings.LastIndex(p, " -> "); i >= 0 {
			p = p[i+4:]
		}
		files = append(files, path.Clean(strings.ReplaceAll(p, "\\", "/")))
	}
	return files
}

func (r *runner) commandArgs(a Args) ([]string, string, error) {
	rel, err := cleanRelPath(a.Path, true)
	if err != nil {
		return nil, "", err
	}
	gitPath := rel
	if gitPath == "" {
		gitPath = "."
	}
	switch a.Action {
	case "status":
		return []string{"status", "--short", "--branch", "--", gitPath}, "", nil
	case "changed_files":
		return r.changedFilesArgs(a, rel)
	case "diff":
		return r.diffArgs(a, rel)
	case "log":
		return r.logArgs(a, rel)
	case "show":
		return r.showArgs(a, rel)
	case "blame":
		return r.blameArgs(a, rel)
	case "branches":
		if a.All {
			return []string{"for-each-ref", "--format=%(refname:short)\t%(objectname)\t%(refname)", "refs/heads/", "refs/remotes/"}, "", nil
		}
		return []string{"for-each-ref", "--format=%(refname:short)\t%(objectname)\t%(refname)", "refs/heads/"}, "", nil
	case "tags":
		return []string{"for-each-ref", "--format=%(refname:short)\t%(objectname)\t%(refname)", "refs/tags/"}, "", nil
	case "tree":
		ref, err := r.commitRef(a.Ref)
		if err != nil {
			return nil, "", err
		}
		return []string{"ls-tree", "-r", "--full-name", ref, "--", gitPath}, "", nil
	case "grep":
		ref, err := r.commitRef(a.Ref)
		if err != nil {
			return nil, "", err
		}
		return []string{"grep", "--no-textconv", "-n", "-F", "-e", a.Query, ref, "--", gitPath}, "", nil
	case "rev_parse":
		if err := validateRef(a.Ref); err != nil {
			return nil, "", err
		}
		return []string{"rev-parse", "--verify", "--end-of-options", a.Ref + "^{commit}"}, "", nil
	case "merge_base":
		base, err := r.commitRef(a.Base)
		if err != nil {
			return nil, "", err
		}
		head, err := r.commitRef(a.Head)
		if err != nil {
			return nil, "", err
		}
		return []string{"merge-base", base, head}, "", nil
	}
	return nil, "", errors.New("不支持的 git action")
}

func (r *runner) changedFilesArgs(a Args, p string) ([]string, string, error) {
	withPath := func(cmd []string) []string {
		if p != "" {
			cmd = append(cmd, "--", p)
		}
		return cmd
	}
	if a.Staged {
		return withPath([]string{"diff", "--no-ext-diff", "--no-textconv", "--name-only", "--cached"}), "", nil
	}
	if a.Unstaged {
		return withPath([]string{"diff", "--no-ext-diff", "--no-textconv", "--name-only"}), "", nil
	}
	if a.Base != "" {
		if err := validateRef(a.Base); err != nil {
			return nil, "", err
		}
		if err := validateRef(a.Head); err != nil {
			return nil, "", err
		}
		return withPath([]string{"diff", "--no-ext-diff", "--no-textconv", "--name-only", a.Base + ".." + a.Head}), "", nil
	}
	return withPath([]string{"status", "--porcelain", "-uall"}), "", nil
}

func (r *runner) diffArgs(a Args, p string) ([]string, string, error) {
	cmd := []string{"diff", "--no-ext-diff", "--no-textconv", "--unified=" + strconv.Itoa(a.Context)}
	switch {
	case a.Staged:
		cmd = append(cmd, "--cached")
	case a.Base != "":
		if err := validateRef(a.Base); err != nil {
			return nil, "", err
		}
		if err := validateRef(a.Head); err != nil {
			return nil, "", err
		}
		cmd = append(cmd, a.Base+".."+a.Head)
	case !a.Unstaged:
		cmd = append(cmd, "HEAD")
	}
	if p != "" {
		cmd = append(cmd, "--", p)
	}
	return cmd, "", nil
}

func (r *runner) showArgs(a Args, p string) ([]string, string, error) {
	ref, err := r.commitRef(a.Ref)
	if err != nil {
		return nil, "", err
	}
	if p == "" {
		cmd := []string{"show", "--no-ext-diff", "--no-textconv", "--stat", "--oneline", "--decorate"}
		if a.Patch {
			cmd = append(cmd, "--patch", "--unified="+strconv.Itoa(a.Context))
		}
		return append(cmd, ref, "--", "."), "", nil
	}
	if p == "." {
		return nil, "", errors.New("show 指定 path 时必须是文件路径")
	}
	prefix, err := r.prefix()
	if err != nil {
		return nil, "", err
	}
	repoPath := path.Clean(prefix + p)
	return []string{"cat-file", "blob", ref + ":" + repoPath}, repoPath, nil
}

func (r *runner) blameArgs(a Args, p string) ([]string, string, error) {
	if p == "" || p == "." {
		return nil, "", errors.New("blame 需要文件 path")
	}
	ref, err := r.commitRef(a.Ref)
	if err != nil {
		return nil, "", err
	}
	cmd := []string{"blame", "--no-textconv", "--date=short"}
	if a.LineStart > 0 {
		end := a.LineEnd
		if end < a.LineStart {
			end = a.LineStart
		}
		cmd = append(cmd, "-L", fmt.Sprintf("%d,%d", a.LineStart, end))
	}
	return append(cmd, ref, "--", p), "", nil
}

func (r *runner) logArgs(a Args, p string) ([]string, string, error) {
	cmd := []string{"log", "--oneline", "--decorate", "--no-ext-diff", "--no-textconv", "--fixed-strings",
		"-n", strconv.Itoa(a.Limit), "--skip=" + strconv.Itoa(a.Skip)}
	if a.Author != "" {
		cmd = append(cmd, "--author="+a.Author)
	}
	if a.Since != "" {
		cmd = append(cmd, "--since="+a.Since)
	}
	if a.Until != "" {
		cmd = append(cmd, "--until="+a.Until)
	}
	if a.Query != "" {
		cmd = append(cmd, "--grep="+a.Query)
	}
	if a.Search != "" {
		cmd = append(cmd, "-S"+a.Search)
	}
	if a.Patch {
		cmd = append(cmd, "--patch", "--unified="+strconv.Itoa(a.Context))
	}
	var revision string
	if a.All {
		cmd = append(cmd, "--all")
	} else {
		ref := a.Ref
		if a.Base != "" {
			ref = a.Head
		}
		head, err := r.commitRef(ref)
		if err != nil {
			return nil, "", err
		}
		revision = head
		if a.Base != "" {
			base, err := r.commitRef(a.Base)
			if err != nil {
				return nil, "", err
			}
			revision = base + ".." + head
		}
	}
	if a.Follow {
		prefix, err := r.prefix()
		if err != nil {
			return nil, "", err
		}
		if prefix != "" {
			return nil, "", errors.New("follow 需要从仓库根目录工作区运行")
		}
		if p == "" || p == "." {
			return nil, "", errors.New("follow 需要单个文件 path")
		}
		cmd = append(cmd, "--follow", "--find-renames")
	}
	if revision != "" {
		cmd = append(cmd, revision)
	}
	if p == "" {
		prefix, err := r.prefix()
		if err != nil {
			return nil, "", err
		}
		if prefix != "" {
			p = "."
		}
	}
	if p != "" {
		cmd = append(cmd, "--", p)
	} else {
		cmd = append(cmd, "--")
	}
	return cmd, "", nil
}
