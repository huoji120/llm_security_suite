package desk

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"net/http"
	"strings"

	"code-review-agent/internal/repository"
)

func (a *App) automation(r *http.Request) (any, error) {
	var v struct {
		settings
		Interval         int
		Reset, DisableCI bool
	}
	if decode(r, &v) != nil || !v.valid() || v.Interval < 0 || v.Interval > 43200 {
		return nil, invalid("自动任务配置无效")
	}
	calls := 10000
	if v.Calls != nil {
		calls = *v.Calls
	}
	return true, changed(a.db.Exec(`UPDATE projects SET minutes=?,tokens=?,calls_limit=?,interval=?,next_poll=0,sync_error='',cursor=CASE WHEN ? THEN '' ELSE cursor END,ci_hash=CASE WHEN ? THEN NULL ELSE ci_hash END WHERE id=? AND source_type='git' AND model_id IS NOT NULL`, v.Minutes, v.Tokens, calls, v.Interval, v.Reset, v.DisableCI, id(r)))
}
func (a *App) rotate(r *http.Request) (any, error) {
	key := token()
	hash := sha256.Sum256([]byte(key))
	err := changed(a.db.Exec(`UPDATE projects SET ci_hash=? WHERE id=? AND model_id IS NOT NULL AND source_type='git'`, hash[:], id(r)))
	return row{"key": key}, err
}

const errAuth = invalid("项目令牌无效")

func (a *App) trigger(r *http.Request) (any, error) {
	var v struct{ SHA string }
	var tid int64
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return nil, errAuth
	}
	hash := sha256.Sum256([]byte(key))
	if decode(r, &v) != nil || !repository.Commit.MatchString(v.SHA) {
		return nil, invalid("请传入完整的 commit SHA")
	}
	err := transaction(a.db, func(tx *sql.Tx) error {
		var saved []byte
		j := job{ProjectID: id(r), Module: "review", Kind: "commit", SHA: v.SHA}
		if err := tx.QueryRow(`SELECT ci_hash,minutes,tokens FROM projects WHERE id=? AND source_type='git'`, id(r)).Scan(&saved, &j.Minutes, &j.Tokens); err != nil || subtle.ConstantTimeCompare(saved, hash[:]) != 1 {
			return errAuth
		}
		var err error
		tid, err = enqueue(tx, j, "ci")
		return err
	})
	return row{"id": tid}, err
}
