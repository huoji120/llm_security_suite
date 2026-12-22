package desk

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) deleteSessions(r *http.Request) (any, error) {
	var v struct {
		Confirm bool
		Items   []struct{ Kind, File string }
	}
	if decode(r, &v) != nil || !v.Confirm || len(v.Items) == 0 || len(v.Items) > 200 {
		return nil, invalid("请确认选择 1–200 个会话")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := map[string]bool{}
	err := a.withSessionRemoval(func(tx *sql.Tx, stage func(string) error) error {
		for _, item := range v.Items {
			key := item.Kind + "/" + strings.ToLower(item.File)
			if seen[key] || !sessionFilename(item.File) || item.Kind != "web" && item.Kind != "legacy" {
				return invalid("会话选择无效或重复")
			}
			seen[key] = true
			root := a.sessionDir
			if item.Kind == "legacy" {
				root = a.legacyDir
			} else {
				tid := sessionID(item.File)
				if tid <= 0 {
					return invalid("会话编号无效")
				}
				if err := a.stageHistory(tx, tid, stage); err != nil {
					return err
				}
				if err := changed(tx.Exec(`UPDATE tasks SET session_hash='',history_bytes=0 WHERE id=? AND session_hash!='' AND state NOT IN ('running','queued')`, tid)); err != nil {
					return invalid("包含运行中、排队中或已删除的会话，未执行批量删除")
				}
			}
			file := filepath.Join(root, item.File)
			stat, err := os.Lstat(file)
			if err != nil || !stat.Mode().IsRegular() {
				return invalid("会话文件已改变或不存在，未执行批量删除")
			}
			if err := stage(file); err != nil {
				return err
			}
		}
		return nil
	})
	return row{"deleted": len(v.Items)}, err
}

// Called with a.mu held. Keep the original files recoverable until SQLite commits.
func (a *App) withSessionRemoval(fn func(*sql.Tx, func(string) error) error) error {
	type moved struct{ old, temp string }
	var removed []moved
	err := transaction(a.db, func(tx *sql.Tx) error {
		return fn(tx, func(path string) error {
			temp := filepath.Join(filepath.Dir(path), ".delete-"+token())
			if err := os.Rename(path, temp); err != nil {
				return err
			}
			removed = append(removed, moved{path, temp})
			return nil
		})
	})
	if err != nil {
		for _, m := range removed {
			if e := os.Rename(m.temp, m.old); e != nil {
				return invalid("删除已回滚，部分会话文件未能还原，请检查目录权限")
			}
		}
		return err
	}
	for _, m := range removed {
		if err := os.Remove(m.temp); err != nil {
			return invalid("记录已删除，但临时文件清理失败，请检查目录权限")
		}
	}
	return nil
}
func (a *App) resumeTask(r *http.Request) (any, error) {
	var hash string
	if err := a.db.QueryRow(`SELECT session_hash FROM tasks WHERE id=?`, id(r)).Scan(&hash); err != nil {
		return nil, err
	}
	if hash != "" {
		r.SetPathValue("file", sessionName(id(r)))
		return a.resumeSession(r)
	}
	var v settings
	if decode(r, &v) != nil || !v.valid() {
		return nil, invalid("请设置本次时长和 Token 上限")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return true, changed(a.db.Exec(`UPDATE tasks SET state='queued',finished=NULL,detail='',minutes=?,tokens=?,infinite=coalesce(?,infinite) WHERE id=? AND state='paused' AND session_hash='' AND started IS NULL`, v.Minutes, v.Tokens, optionalBool(v.Infinite), id(r)))
}
