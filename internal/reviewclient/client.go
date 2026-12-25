// Package reviewclient runs the local, read-only source review pipeline.
package reviewclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"code-review-agent/internal/gitquery"
	"code-review-agent/internal/repository"
	wire "code-review-agent/internal/reviewwire"
)

type Project struct {
	wire.Source
	Path string
}
type Config struct {
	Server, Name, Password string
	Python                 string
	Projects               []Project
}
type Client struct {
	key     string
	cfg     Config
	http    *http.Client
	catalog []wire.Source
	paths   map[wire.Source]string
	roots   []string
	cache   string
}

func New(cfg Config, cache string) (*Client, error) {
	cfg.Server = strings.TrimRight(cfg.Server, "/")
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("server 须为 http://主机:端口 或 https://主机:端口")
	}
	if strings.TrimSpace(cfg.Name) == "" || len(cfg.Name) > 120 || len(cfg.Password) < 8 || len(cfg.Password) > 256 || len(cfg.Projects) > 100 {
		return nil, errors.New("请检查上线名称、连接密码和授权来源数量")
	}
	c := &Client{cfg: cfg, cache: cache, catalog: []wire.Source{}, paths: map[wire.Source]string{}, http: &http.Client{Timeout: 25 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, p := range cfg.Projects {
		if strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 || c.paths[p.Source] != "" {
			return nil, errors.New("项目别名为空或重复")
		}
		if p.Type != "local" {
			return nil, fmt.Errorf("项目 %s 类型无效：客户端只配置本地目录，Git 仓库与分支由服务端指定", p.Name)
		}
		if p.Branch != "" || !repository.LocalRoot(p.Path) {
			return nil, fmt.Errorf("项目 %s 需要本地绝对目录且无需分支", p.Name)
		}
		c.catalog = append(c.catalog, p.Source)
		c.paths[p.Source] = p.Path
	}
	if err := c.setWorkspace(u.Hostname()); err != nil {
		return nil, err
	}
	return c, nil
}

var ErrRevoked = errors.New("配对失败或凭据已撤销，请检查密码、客户端版本和系统时间")
var errStopped = errors.New("任务已停止")

func (c *Client) send(ctx context.Context, s wire.Submission) (wire.Assignment, error) {
	w, err := c.exchange(ctx, s)
	if err != nil {
		return w, err
	}
	if check := w.Check; check != nil && (s.Event == "next" || s.Event == "heartbeat") {
		w.Check = nil
		// A lost diagnostic result must not discard a simultaneous task.
		_, e := c.exchange(ctx, wire.Submission{Event: "directory_result", CheckID: check.ID, CheckStatus: c.directoryStatus(check.Path)})
		if errors.Is(e, ErrRevoked) {
			return w, e
		}
	}
	return w, nil
}

func (c *Client) exchange(ctx context.Context, s wire.Submission) (wire.Assignment, error) {
	var out wire.Assignment
	if c.key == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Server+"/worker", nil)
		if err != nil {
			return out, err
		}
		res, err := c.http.Do(req)
		if err != nil {
			return out, err
		}
		salt, err := io.ReadAll(io.LimitReader(res.Body, 33))
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK || len(salt) != 32 {
			return out, errors.New("无法获取工作台配对参数，请检查服务地址和版本")
		}
		c.key = wire.Key(c.cfg.Password, salt)
		c.cfg.Password = ""
	}
	if s.Event == "next" {
		s.DirectoryAPI = true
		s.RemoteAPI = true
		s.ConversationAPI = true
		s.Name = c.cfg.Name
		s.Platform = runtime.GOOS
		s.Catalog = c.catalog
	}
	b, err := wire.Seal(c.key, s)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Server+"/worker", bytes.NewReader(b))
	if err != nil {
		return out, err
	}
	req.Header.Set("X-Review-Client", wire.Tag(c.key))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if resp.Header.Get("X-Review-Auth") == "rejected" {
			return out, ErrRevoked
		}
		return out, errors.New("连接暂未通过网关验证")
	case 409:
		return out, errStopped
	case 200:
	default:
		return out, fmt.Errorf("工作台返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return out, err
	}
	return wire.OpenReply(c.key, b, raw)
}

// Cycle performs at most one assignment. Recheck the directory on this
// machine before every snapshot, including after a reconnect or resume.
func (c *Client) Cycle(ctx context.Context) error {
	contact, stop := context.WithTimeout(ctx, 12*time.Second)
	w, err := c.send(contact, wire.Submission{Event: "next"})
	stop()
	if err != nil || w.Project == 0 {
		return err
	}
	if w.Task > 0 && !w.RemoteAPI {
		_, _ = c.send(ctx, wire.Submission{Event: "finish", Task: w.Task, Project: w.Project, Failure: "请升级工作台，当前版本不支持远程工具协议"})
		return errors.New("工作台版本不支持远程工具，请同步升级")
	}
	path, ok := c.paths[w.Source]
	if w.Source.Type == "git" {
		if !repository.Valid(w.Source.Name, w.Source.Branch) {
			_, _ = c.send(ctx, wire.Submission{Event: "finish", Task: w.Task, Project: w.Project, Failure: "服务端指定的 Git 仓库地址或扫描分支无效"})
			return errors.New("服务端指定的 Git 仓库地址或扫描分支无效")
		}
		path, ok = w.Source.Name, true
	} else if w.Source.Type == "network" {
		ok = true
	} else if w.Source.Directory && w.Source.Type == "local" && w.Source.Branch == "" && w.Kind == "snapshot" {
		path = filepath.Clean(w.Source.Name)
		ok = c.directoryStatus(path) == "ok"
	}
	if !ok {
		_, e := c.send(ctx, wire.Submission{Event: "finish", Task: w.Task, Project: w.Project, Failure: "项目来源不可用，请重新测试目录或检查仓库设置"})
		if e != nil {
			return e
		}
		return errors.New("客户端项目来源不可用")
	}
	run, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := c.heartbeat(run, w.Task); err != nil {
			cancel(err)
		}
	}()
	result := wire.Submission{Event: "finish", Task: w.Task, Project: w.Project, Cursor: w.Cursor}
	err = c.perform(run, w, path, &result)
	cancel(nil)
	<-done
	if errors.Is(context.Cause(run), ErrRevoked) || errors.Is(err, ErrRevoked) {
		return ErrRevoked
	}
	if err != nil {
		result.Failure = "客户端执行或连接中断，请检查本机日志后继续"
		if errors.Is(err, repository.ErrLimit) || errors.Is(err, repository.ErrGit) {
			result.Failure = err.Error()
		}
	}
	finish, end := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer end()
	_, e := c.send(finish, result)
	if e != nil {
		return e
	}
	return err
}
func reconnectDelay(previous time.Duration) time.Duration {
	return min(15*time.Second, max(time.Second, previous*2))
}

// Heartbeats are idempotent. Never repeat an ambiguous section/summary
// submission: the server may have already committed its tool side effects.
func (c *Client) heartbeat(ctx context.Context, task int64) error {
	const interval = 6 * time.Second
	timer := time.NewTimer(interval)
	defer timer.Stop()
	lastOK := time.Now()
	var retry time.Duration
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		until := lastOK.Add(28 * time.Second)
		pulse, end := context.WithTimeout(ctx, min(interval, time.Until(until)))
		_, err := c.send(pulse, wire.Submission{Event: "heartbeat", Task: task})
		end()
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			if retry != 0 {
				log.Print("心跳已恢复")
			}
			lastOK = time.Now()
			retry = 0
			timer.Reset(interval)
			continue
		}
		if errors.Is(err, ErrRevoked) || errors.Is(err, errStopped) || time.Until(until) <= 0 {
			return err
		}
		retry = reconnectDelay(retry)
		log.Printf("心跳中断，%s 后重试", retry)
		timer.Reset(min(retry, time.Until(until)))
	}
}

func (c *Client) perform(ctx context.Context, w wire.Assignment, path string, result *wire.Submission) error {
	var err error
	changes := ""
	var manifest, digest string
	gitOK := false
	if w.Source.Type == "network" {
		if w.Kind != "network" {
			return errors.New("无效任务类型")
		}
		if err := os.MkdirAll(c.cache, 0700); err != nil {
			return err
		}
		dir, e := os.MkdirTemp(c.cache, "guardian-")
		if e != nil {
			return e
		}
		path = dir
		defer os.RemoveAll(dir)
		manifest = "内网评估授权范围：" + w.Scope
		digest = fmt.Sprintf("%x", sha256.Sum256([]byte("remote-network:"+w.Scope)))
	} else if w.Source.Type == "git" {
		g := repository.Repo{Source: path, Branch: w.Source.Branch, Dir: filepath.Join(c.cache, fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\n"+w.Source.Branch))))}
		fetch, stop := context.WithTimeout(ctx, 3*time.Minute)
		defer stop()
		tip, e := g.Fetch(fetch)
		if e != nil {
			return e
		}
		if w.Kind == "poll" {
			result.SHA = tip
			result.Commits, err = g.Since(fetch, w.Cursor, tip)
			return err
		}
		if w.Kind == "snapshot" {
			if w.SHA == "" {
				w.SHA = tip
			}
		} else if w.Kind != "commit" {
			return errors.New("无效任务类型")
		}
		var cleanup func()
		path, cleanup, err = g.Checkout(fetch, w.SHA, tip)
		if err != nil {
			return err
		}
		defer cleanup()
		if w.Kind == "commit" {
			changes, err = g.Changes(fetch, w.SHA)
			if err != nil {
				return err
			}
		}
	} else if w.Kind == "snapshot" {
		if !repository.LocalRoot(path) {
			return errors.New("项目目录不可用")
		}
	} else {
		return errors.New("目录项目只支持快照")
	}
	if err != nil {
		return err
	}
	if w.Source.Type != "network" {
		if w.Agents != 1 {
			return errors.New("需要单主 Agent 工作台，请更新管理端")
		}
		var e error
		manifest, digest, e = repository.Manifest(ctx, path)
		if e != nil {
			return e
		}
		if changes != "" {
			manifest = "本提交变更路径（请按需读取文件）：\n" + changes + "\n" + manifest
		}
		if w.Source.Type == "git" {
			digest = fmt.Sprintf("%x", sha256.Sum256([]byte("remote-git:"+w.SHA)))
		}
		gitOK = gitquery.Available(path)
	} else {
		if w.Agents != 1 {
			return errors.New("需要单主 Agent 工作台，请更新管理端")
		}
	}
	service, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- c.serveTools(service, w.Task, path) }()
	defer func() { stop(); <-done }()
	ack, err := c.send(ctx, wire.Submission{Event: "start", Task: w.Task, SHA: w.SHA, Total: 1, Digest: digest, Git: gitOK})
	if err != nil {
		return err
	}
	if len(ack.Completed) != 2 || len(ack.Rounds) != 2 || ack.Completed[0] < 0 || ack.Completed[0] > 1 || ack.Completed[1] < 0 || ack.Completed[1] > 1 {
		return errors.New("工作台未返回有效进度")
	}
	for _, n := range ack.Rounds {
		if n < 0 {
			return errors.New("会话进度无效")
		}
	}
	// One primary receives each authorized section exactly once. Child model
	// activity never grants the server another filesystem read.
	round := ack.Rounds[1]
	for k := ack.Completed[1]; k < 1; k++ {
		if err = c.review(ctx, wire.Submission{Event: "section", Task: w.Task, Member: 1, Part: k + 1, Round: round, Text: manifest}); err != nil {
			return err
		}
		round = 0
		// The workbench returns More=false when a finite-mode primary ends the task.
		return nil
	}
	if ack.Completed[0] > 0 {
		return nil
	}
	return c.review(ctx, wire.Submission{Event: "summary", Task: w.Task, Round: ack.Rounds[0]})
}

// The client owns the generation loop. The gateway can only acknowledge a
// completed review or request another model round for the same section.
func (c *Client) review(ctx context.Context, section wire.Submission) error {
	if section.Round > 0 {
		section.Text = ""
	}
	for ; ctx.Err() == nil; section.Round++ {
		reply, err := c.send(ctx, section)
		if err != nil {
			return err
		}
		if !reply.More {
			return nil
		}
		section.Text = ""
	}
	return context.Cause(ctx)
}
func (c *Client) Run(ctx context.Context) error {
	log.Printf("Review Desk · %s · 可在工作台填写项目目录", c.cfg.Name)
	if len(c.roots) > 0 {
		log.Printf("远程项目工作区：%v", c.roots)
	}
	var retry time.Duration
	for ctx.Err() == nil {
		err := c.Cycle(ctx)
		if errors.Is(err, ErrRevoked) {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		delay := 5 * time.Second
		if err != nil {
			retry = reconnectDelay(retry)
			delay = retry
			log.Printf("连接或任务中断：%v，%s 后自动重连", err, delay)
		} else if retry > 0 {
			log.Print("已重新连接工作台")
			retry = 0
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	if c.key != "" {
		bye, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = c.send(bye, wire.Submission{Event: "offline"})
	}
	return nil
}
