package desk

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"code-review-agent/internal/reviewclient"
)

// Service the same encrypted channel as the normal polling loop, with shorter
// idle intervals so the test does not wait five seconds for each check.
func directoryTest(t *testing.T, a *App, c *reviewclient.Client, dir string, status int) row {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	done := make(chan error, 1)
	go func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				done <- nil
				return
			case <-tick.C:
				if err := c.Cycle(ctx); err != nil {
					done <- err
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil && !strings.Contains(err.Error(), "context canceled") {
			t.Error(err)
		}
	}()
	return request(t, a, "clients/1/test-directory", row{"path": dir}, status)
}

func TestBrowserDirectoryBinding(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	srv := httptest.NewServer(a.WorkerHandler())
	defer srv.Close()
	request(t, a, "clients", row{"password": "directory-test"}, 200)
	c, err := reviewclient.New(reviewclient.Config{Server: srv.URL, Password: "directory-test", Name: "desktop"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, second := t.TempDir(), t.TempDir()
	request(t, a, "clients/1/test-directory", row{"path": first}, 400)
	if err = c.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(first, "not-a-folder.go")
	if err = os.WriteFile(file, []byte("package demo"), 0600); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{file: "不是目录", filepath.Join(first, "missing"): "不存在", "relative": "绝对目录"} {
		res := directoryTest(t, a, c, p, 400)
		if !strings.Contains(res["error"].(string), want) {
			t.Fatal(res)
		}
	}
	for i, dir := range []string{first, second} {
		res := directoryTest(t, a, c, dir, 200)
		body := row{"client_id": 1, "name": []string{"first", "second"}[i], "source_type": "local", "source": dir + "-different", "check_id": res["check_id"]}
		request(t, a, "projects", body, 400)
		body["source"] = dir
		request(t, a, "projects", body, 200)
		body["name"] = "proof-reuse"
		request(t, a, "projects", body, 400)
	}
	if err = c.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	projects := request(t, a, "state", nil, 200)["projects"].([]any)
	if len(projects) != 2 {
		t.Fatal(projects)
	}
	for _, p := range projects {
		if p.(row)["online"] != float64(1) || p.(row)["directory"] != float64(1) {
			t.Fatal(p)
		}
	}
	res := directoryTest(t, a, c, second, 200)
	request(t, a, "projects/1/bind", row{"client_id": 1, "source_type": "local", "source": second, "check_id": res["check_id"]}, 200)
	var count int
	if err = a.db.QueryRow(`SELECT count(*) FROM projects WHERE source=?`, second).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
