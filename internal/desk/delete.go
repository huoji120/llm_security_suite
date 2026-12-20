package desk

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// Existing databases use INTEGER PRIMARY KEY, which reuses a removed maximum.
// These IDs also travel in client messages, checkpoint names and forum handles.
// table is always a literal supplied by the insert statement.
func nextRecordID(table string) string {
	return `max(coalesce((SELECT max(id) FROM ` + table + `),0),coalesce((SELECT highest FROM deleted_ids WHERE kind='` + table + `'),0))+1`
}

// Select explicit IDs now. Never expand a confirmed selection to tasks created
// while the operator was reviewing it.
func (a *App) deletableTasks(r *http.Request) (any, error) {
	pid, err := strconv.ParseInt(r.URL.Query().Get("project"), 10, 64)
	if err != nil || pid < 0 {
		return nil, invalid("项目编号无效")
	}
	rows, err := a.db.Query(`SELECT id FROM tasks WHERE (?=0 OR project_id=?) AND state NOT IN ('running','queued') ORDER BY id DESC`, pid, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return nil, err
		}
		ids = append(ids, tid)
	}
	return row{"ids": ids}, rows.Err()
}
func (a *App) deleteTasks(r *http.Request) (any, error)    { return a.deleteRecords(r, false) }
func (a *App) deleteProjects(r *http.Request) (any, error) { return a.deleteRecords(r, true) }
func (a *App) deleteRecords(r *http.Request, projects bool) (any, error) {
	var v struct {
		IDs     []int64
		Confirm bool
	}
	if decode(r, &v) != nil || !v.Confirm || len(v.IDs) == 0 {
		return nil, invalid("请确认要永久删除的记录")
	}
	selected := make(map[int64]bool, len(v.IDs))
	for _, id := range v.IDs {
		if id <= 0 || selected[id] {
			return nil, invalid("编号无效或重复")
		}
		selected[id] = true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, run := range a.runs {
		if projects && selected[run.assignment.Project] || !projects && selected[run.task] {
			return nil, invalid("存在运行中或正在同步的项目，请先停止任务或等待同步结束")
		}
	}
	err := a.withSessionRemoval(func(tx *sql.Tx, stage func(string) error) error {
		if _, err := tx.Exec(`CREATE TEMP TABLE purge_projects(id INTEGER PRIMARY KEY);
 CREATE TEMP TABLE purge_tasks(id INTEGER PRIMARY KEY);
 CREATE TEMP TABLE purge_posts(id INTEGER PRIMARY KEY)`); err != nil {
			return err
		}
		scope := `INSERT INTO purge_tasks SELECT id FROM tasks WHERE id IN (SELECT value FROM json_each(?))`
		if projects {
			scope = `INSERT INTO purge_projects SELECT id FROM projects WHERE id IN (SELECT value FROM json_each(?))`
		}
		res, err := tx.Exec(scope, encode(v.IDs))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != int64(len(v.IDs)) {
			return invalid("选择的记录已变更，请刷新后重新选择")
		}
		if projects {
			if _, err = tx.Exec(`INSERT INTO purge_tasks SELECT id FROM tasks WHERE project_id IN purge_projects`); err != nil {
				return err
			}
		}
		var busy bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id IN purge_tasks AND state IN ('running','queued'))`).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return invalid("包含运行中或排队中的任务，请先停止；本次未删除任何记录")
		}
		files, err := query(tx, `SELECT id FROM tasks WHERE id IN purge_tasks`)
		if err != nil {
			return err
		}
		for _, f := range files {
			tid := f["id"].(int64)
			// Stage every checkpoint/history file for deleted tasks, even when
			// session_hash/history_bytes metadata was already cleared.
			for _, file := range []string{filepath.Join(a.sessionDir, sessionName(tid)), filepath.Join(a.sessionDir, historyName(tid))} {
				st, e := os.Lstat(file)
				if errors.Is(e, os.ErrNotExist) {
					continue
				}
				if e != nil || !st.Mode().IsRegular() {
					return invalid("关联会话不是常规文件或无法访问")
				}
				if err = stage(file); err != nil {
					return err
				}
			}
		}
		// Removing a topic removes its replies, including replies by other authors.
		// Removing just a reply leaves the rest of the thread intact.
		if _, err = tx.Exec(`INSERT INTO purge_posts SELECT id FROM posts WHERE task_id IN purge_tasks OR project_id IN purge_projects;
 INSERT OR IGNORE INTO purge_posts SELECT id FROM posts WHERE parent IN purge_posts;`); err != nil {
			return err
		}
		for _, table := range []string{"projects", "tasks", "posts"} {
			if _, err = tx.Exec(`INSERT INTO deleted_ids(kind,highest) SELECT ?,max(id) FROM purge_`+table+` HAVING count(*)>0 ON CONFLICT(kind) DO UPDATE SET highest=max(highest,excluded.highest)`, table); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`DELETE FROM forum_inbox WHERE post_id IN purge_posts OR task_id IN purge_tasks;
 DELETE FROM forum_deletions WHERE post_id IN purge_posts;
 UPDATE forum_deletions SET task_id=NULL WHERE task_id IN purge_tasks;
 DELETE FROM forum_topics WHERE post_id IN purge_posts;
 DELETE FROM forum_pins WHERE post_id IN purge_posts;
 DELETE FROM posts WHERE id IN purge_posts;
 DELETE FROM forum_boards WHERE project_id IN purge_projects;
 DELETE FROM guardian_approvals WHERE task_id IN purge_tasks;
 DELETE FROM guardian_assets WHERE project_id IN purge_projects;
 DELETE FROM guardian_risks WHERE project_id IN purge_projects;
 DELETE FROM guardian_endpoints WHERE project_id IN purge_projects;
 DELETE FROM guardian_alerts WHERE project_id IN purge_projects;
 DELETE FROM guardian_memory WHERE project_id IN purge_projects;
 DELETE FROM guardian_forum_posts WHERE topic_id IN (SELECT id FROM guardian_forum_topics WHERE project_id IN purge_projects);
 DELETE FROM guardian_forum_topics WHERE project_id IN purge_projects;
 DELETE FROM recommendations WHERE task_id IN purge_tasks;
 UPDATE knowledge SET source=NULL WHERE source IN purge_tasks;
 DELETE FROM remote_actions WHERE task_id IN purge_tasks;
 DELETE FROM calls WHERE task_id IN purge_tasks;
 DELETE FROM agent_messages WHERE task_id IN purge_tasks;
 DELETE FROM agent_turns WHERE task_id IN purge_tasks;
 DELETE FROM members WHERE task_id IN purge_tasks;
 DELETE FROM tasks WHERE id IN purge_tasks;
 UPDATE findings SET author_task=NULL,author_member='' WHERE author_task IN purge_tasks AND project_id NOT IN purge_projects;
 DELETE FROM findings WHERE project_id IN purge_projects;
 DELETE FROM projects WHERE id IN purge_projects;
 DROP TABLE purge_posts;DROP TABLE purge_tasks;DROP TABLE purge_projects;`)
		return err
	})
	return row{"deleted": len(v.IDs)}, err
}
