package reviewclient

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"code-review-agent/internal/filequery"
	"code-review-agent/internal/gitquery"
	wire "code-review-agent/internal/reviewwire"
)

type cappedOutput struct {
	mu        sync.Mutex
	b         []byte
	truncated bool
}

func (b *cappedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	room := 256*1024 - len(b.b)
	if n > room {
		b.truncated = true
	}
	b.b = append(b.b, p[:min(n, room)]...)
	return n, nil
}
func (c *Client) python(ctx context.Context, dir string, v wire.PythonArgs) any {
	timeout := v.Timeout
	if timeout == 0 {
		timeout = 30
	}
	ctx, stop := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer stop()
	binary := c.cfg.Python
	if binary == "" {
		for _, candidate := range []string{"python", "python3"} {
			if p, err := exec.LookPath(candidate); err == nil && !strings.Contains(strings.ToLower(p), "windowsapps") {
				binary = p
				break
			}
		}
	}
	if binary == "" {
		return map[string]any{"error": "客户端未找到 Python 3，请安装或用 -python 指定解释器"}
	}
	payload, _ := json.Marshal(v)
	boot := "import sys,json,os\np=json.load(sys.stdin)\nargs=p.get('args',{})\nexec(compile(p['code'],'<agent-python>','exec'),{'__name__':'__main__','__file__':'<agent-python>','args':args})\n"
	cmd := exec.CommandContext(ctx, binary, "-u", "-c", boot)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(string(payload))
	cmd.WaitDelay = 2 * time.Second
	// This is ordinary unsandboxed CPython. Do not leak the worker credential
	// that may have been supplied via its environment to the generated script.
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "REVIEW_CLIENT_PASSWORD=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	configurePythonProcess(cmd)
	var output cappedOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	started := time.Now()
	err := cmd.Run()
	exit := 0
	if err != nil {
		exit = -1
		if e, ok := err.(*exec.ExitError); ok {
			exit = e.ExitCode()
		}
	}
	output.mu.Lock()
	defer output.mu.Unlock()
	text := strings.ToValidUTF8(string(output.b), "�")
	result := map[string]any{"output": text, "exit_code": exit, "truncated": output.truncated, "elapsed_ms": time.Since(started).Milliseconds(), "timeout": ctx.Err() == context.DeadlineExceeded}
	if err != nil && cmd.ProcessState == nil {
		result["error"] = err.Error()
	}
	return result
}
func (c *Client) execute(ctx context.Context, dir string, command wire.RemoteCommand) json.RawMessage {
	parsed, err := wire.DecodeTool(command.Tool, string(command.Arguments))
	var output any
	if err != nil {
		output = map[string]any{"error": err.Error()}
	} else {
		switch v := parsed.(type) {
		case wire.ReadArgs:
			output = readPaths(ctx, dir, v)
		case wire.PythonArgs:
			output = c.python(ctx, dir, v)
		case gitquery.Args:
			output = c.gitInspect(ctx, dir, v)
		case filequery.ListArgs:
			output = c.listFiles(dir, v)
		case filequery.SearchArgs:
			output = c.searchContent(dir, v)
		}
	}
	raw, err := json.Marshal(output)
	if err != nil {
		raw = []byte(`{"error":"输出编码失败"}`)
	}
	return raw
}

// A command is executed once per task. Lost result acknowledgments resend the
// same bytes, never rerun Python. Multiple agents can have commands in flight.
func (c *Client) serveTools(ctx context.Context, task int64, dir string) error {
	type completed struct {
		id  string
		out json.RawMessage
	}
	results := make(chan completed, 2)
	seen := map[string]bool{}
	var pending *completed
	active := 0
	run, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { stop(); wg.Wait() }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			stop()
			return nil
		case <-timer.C:
		}
		if pending == nil {
			select {
			case v := <-results:
				pending = &v
				active--
			default:
			}
		}
		msg := wire.Submission{Event: "remote_poll", Task: task}
		if pending != nil {
			msg.Event = "remote_result"
			msg.Result = &wire.RemoteResult{ID: pending.id, Output: pending.out}
		}
		pulse, end := context.WithTimeout(run, 6*time.Second)
		w, err := c.send(pulse, msg)
		end()
		if err != nil {
			if err == ErrRevoked || err == errStopped {
				stop()
				return err
			}
			timer.Reset(time.Second)
			continue
		}
		if pending != nil {
			pending = nil
		}
		if command := w.Remote; command != nil && !seen[command.ID] {
			if active >= 2 {
				stop()
				return fmt.Errorf("远程执行队列过载")
			}
			seen[command.ID] = true
			active++
			wg.Add(1)
			go func(command wire.RemoteCommand) {
				defer wg.Done()
				out := c.execute(run, dir, command)
				select {
				case results <- completed{command.ID, out}:
				case <-run.Done():
				}
			}(*command)
		}
		timer.Reset(150 * time.Millisecond)
	}
}
