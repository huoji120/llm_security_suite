package reviewclient

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func configurePythonProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		ctx, end := context.WithTimeout(context.Background(), 3*time.Second)
		defer end()
		_ = exec.CommandContext(ctx, "taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
		_ = cmd.Process.Kill()
		return nil
	}
}
