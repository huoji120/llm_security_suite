package reviewclient

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func TestReadSelectorsAndParallelFiles(t *testing.T) {
	dir := t.TempDir()
	var text strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&text, "line-%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(text.String()), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{{"a.txt:50-51:raw", "line-50\nline-51\n"}, {"a.txt:raw:3+2", "line-3\nline-4\n"}, {"a.txt:1,3:raw", "line-1\nline-3\n"}, {"a.txt:-2:raw", "line-99\nline-100\n"}, {"a.txt:2", "1: line-1\n2: line-2\n3: line-3\n4: line-4\n5: line-5\n"}} {
		got := readPath(context.Background(), dir, tc.path)
		if got["content"] != tc.want {
			t.Fatal(tc.path, got)
		}
	}
	out := readPaths(context.Background(), dir, wire.ReadArgs{Paths: []string{"a.txt:1:raw", "missing.txt", ".:raw"}}).(map[string]any)["files"].([]map[string]any)
	if out[0]["content"] != "line-1\n" || out[1]["error"] == nil || !strings.Contains(out[2]["content"].(string), "a.txt") {
		t.Fatal(out)
	}
	for _, bad := range []string{"a.txt:3-2", "a.txt:1+0", "a.txt:1,:raw", "a.txt:-0"} {
		if readPath(context.Background(), dir, bad)["error"] == nil {
			t.Fatal(bad)
		}
	}
	within := strings.Repeat("abcdefghij\n", 2700)
	if err := os.WriteFile(filepath.Join(dir, "within.txt"), []byte(within), 0600); err != nil {
		t.Fatal(err)
	}
	single := readPath(context.Background(), dir, "within.txt:raw")
	if single["truncated"] != false || single["content"] != within {
		t.Fatal("read split a file below 32 KiB")
	}
	huge := strings.Repeat("abc\n", 10000)
	os.WriteFile(filepath.Join(dir, "huge"), []byte(huge), 0600)
	page := readPath(context.Background(), dir, "huge")
	if page["truncated"] != true || page["next_path"] == nil {
		t.Fatal("missing pagination")
	}
}
func externalPython(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("python"); err == nil {
		return p
	}
	if p, err := exec.LookPath("python3"); err == nil {
		return p
	}
	t.Fatal("Python is required for client acceptance")
	return ""
}
func TestExternalPythonUnsandboxedBounds(t *testing.T) {
	c := Client{cfg: Config{Python: externalPython(t)}}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "marker")
	args, _ := json.Marshal(map[string]string{"path": outside})
	result := c.python(context.Background(), dir, wire.PythonArgs{Code: "from pathlib import Path\nimport json,re,math,ast,sqlite3,concurrent.futures,sys\nPath(args['path']).write_text('external')\nprint(Path.cwd().name)\nprint(sys.executable)", Args: args}).(map[string]any)
	if result["exit_code"] != 0 {
		t.Fatal(result)
	}
	if b, e := os.ReadFile(outside); e != nil || string(b) != "external" {
		t.Fatal("client Python was not ordinary external Python", e)
	}
	full := c.python(context.Background(), dir, wire.PythonArgs{Code: "print('x'*400000)"}).(map[string]any)
	if full["truncated"] != true || len(full["output"].(string)) > 256<<10 {
		t.Fatal("unbounded Python output")
	}
	timed := c.python(context.Background(), dir, wire.PythonArgs{Code: "while True: pass", Timeout: 1}).(map[string]any)
	if timed["timeout"] != true || timed["exit_code"] == 0 {
		t.Fatal(timed)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	res := c.python(cancelled, dir, wire.PythonArgs{Code: "print('must not run')"}).(map[string]any)
	if res["exit_code"] == 0 {
		t.Fatal(res)
	}
}
