package desk

import (
	"net/http"
	"strings"
	"time"

	wire "code-review-agent/internal/reviewwire"
)

// One outstanding operator request per client. The existing encrypted poll
// or heartbeat carries it; it never takes a task slot or reads project data.
type directoryRequest struct {
	check   wire.DirectoryCheck
	done    chan struct{}
	status  string
	expires time.Time
}

func (a *App) clearCheckLocked(cid int64) {
	if q := a.checks[cid]; q != nil {
		delete(a.checks, cid)
		if q.status == "" {
			q.status = "offline"
			close(q.done)
		}
	}
}
func (a *App) pendingCheckLocked(cid int64) *wire.DirectoryCheck {
	if q := a.checks[cid]; q != nil && q.status == "" {
		return &q.check
	}
	return nil
}
func (a *App) testDirectory(r *http.Request) (any, error) {
	var v struct{ Path string }
	cid := id(r)
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(v.Path)
	if cid <= 0 || !text(dir, 1024) || strings.ContainsAny(dir, "\r\n\x00") {
		return nil, invalid("请输入客户端的项目目录")
	}
	a.mu.Lock()
	var supported bool
	err := a.db.QueryRow(`SELECT directory_api FROM clients WHERE id=? AND enabled=1 AND last_seen>=unixepoch()-30`, cid).Scan(&supported)
	if err != nil {
		a.mu.Unlock()
		return nil, invalid("客户端不在线")
	}
	if !supported {
		a.mu.Unlock()
		return nil, invalid("当前客户端版本不支持目录测试，请更新并重启客户端")
	}
	if q := a.checks[cid]; q != nil && q.status == "" {
		a.mu.Unlock()
		return nil, invalid("客户端正在测试其他目录，请稍后重试")
	}
	q := &directoryRequest{check: wire.DirectoryCheck{ID: token(), Path: dir}, done: make(chan struct{})}
	a.checks[cid] = q
	a.mu.Unlock()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case <-q.done:
		switch q.status {
		case "ok":
			return row{"path": dir, "check_id": q.check.ID}, nil
		case "missing":
			return nil, invalid("目录不存在")
		case "file":
			return nil, invalid("路径存在，但不是目录")
		case "invalid":
			return nil, invalid("请输入本机绝对目录，不支持根目录、网络路径和链接")
		case "outside":
			return nil, invalid("目录超出远程客户端的工作区，请使用其启动目录下的项目")
		case "offline":
			return nil, invalid("客户端已离线")
		default:
			return nil, invalid("客户端无法访问该目录")
		}
	case <-r.Context().Done():
	case <-a.ctx.Done():
	case <-timer.C:
	}
	a.mu.Lock()
	if a.checks[cid] == q {
		a.clearCheckLocked(cid)
	}
	a.mu.Unlock()
	return nil, invalid("目录测试超时，请检查客户端连接")
}
