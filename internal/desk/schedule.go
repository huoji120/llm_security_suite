package desk

import (
	"database/sql"
	"time"
)

type dueSchedule struct {
	id         int64
	minutes    int
	tokens     int64
	calls      int
	interval   int
	autoUpdate bool
	cursor     string
	sourceType string
	pending    bool
}

// scheduleDueLocked runs under a.mu. Each enabled project creates at most one
// queued/running scheduled snapshot at a time, so slow tasks never build a backlog.
func (a *App) scheduleDueLocked() {
	now := time.Now().Unix()
	rows, err := a.db.Query(`SELECT p.id,coalesce(p.minutes,30),coalesce(p.tokens,100000),coalesce(p.calls_limit,10000),p.schedule_minutes,p.auto_update,coalesce(p.cursor,''),p.source_type,
 EXISTS(SELECT 1 FROM tasks t WHERE t.project_id=p.id AND t.kind='snapshot' AND t.origin='schedule' AND t.state IN ('queued','running'))
 FROM projects p
 WHERE p.source_type IN ('git','local') AND p.model_id IS NOT NULL AND p.schedule_minutes>0 AND p.next_schedule<=unixepoch()
 ORDER BY p.next_schedule,p.id LIMIT 20`)
	if err != nil {
		return
	}
	var due []dueSchedule
	for rows.Next() {
		var d dueSchedule
		if err = rows.Scan(&d.id, &d.minutes, &d.tokens, &d.calls, &d.interval, &d.autoUpdate, &d.cursor, &d.sourceType, &d.pending); err != nil {
			rows.Close()
			return
		}
		due = append(due, d)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return
	}
	rows.Close()
	for _, d := range due {
		next := now + int64(d.interval)*60
		setError := func(msg string) {
			_, _ = a.db.Exec(`UPDATE projects SET next_schedule=?,schedule_error=? WHERE id=? AND schedule_minutes=?`, next, msg, d.id, d.interval)
		}
		if d.pending {
			setError("上一轮定时任务仍在执行，本次跳过")
			continue
		}
		sha := ""
		if d.sourceType == "git" && !d.autoUpdate {
			if d.cursor == "" {
				setError("Git 分支尚未同步，请启用自动更新分支或先运行自动扫描")
				continue
			}
			sha = d.cursor
		}
		j := job{
			settings:  settings{Minutes: &d.minutes, Tokens: &d.tokens, Calls: &d.calls},
			ProjectID: d.id,
			Module:    "review",
			Kind:      "snapshot",
			SHA:       sha,
		}
		err := transaction(a.db, func(tx *sql.Tx) error {
			if _, err := enqueue(tx, j, "schedule"); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE projects SET next_schedule=?,schedule_error='' WHERE id=? AND schedule_minutes=?`, next, d.id, d.interval)
			return err
		})
		if err != nil {
			setError(publicError(err))
		}
	}
}
