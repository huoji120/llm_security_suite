package desk

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
)

// Older posts were owned by a task. Keep the task as optional provenance so
// a project can host discussions even before its first scan.
func migrateForum(tx *sql.Tx) error {
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('posts') WHERE name='task_id' AND "notnull"=1)`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.Exec(`ALTER TABLE posts RENAME TO old_task_posts; ALTER TABLE forum_pins RENAME TO old_task_pins`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS posts(
  id INTEGER PRIMARY KEY,project_id INTEGER NOT NULL REFERENCES projects,task_id INTEGER REFERENCES tasks,
  parent INTEGER REFERENCES posts,author TEXT NOT NULL,title TEXT NOT NULL,body TEXT NOT NULL,created INTEGER DEFAULT(unixepoch())
 );
 CREATE TABLE IF NOT EXISTS forum_pins(post_id INTEGER PRIMARY KEY REFERENCES posts ON DELETE CASCADE,author TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS project_discussion ON posts(project_id,parent,id);
 CREATE INDEX IF NOT EXISTS discussion_source ON posts(task_id,id);`); err != nil {
		return err
	}
	if !legacy {
		return nil
	}
	// A missing project fails the NOT NULL constraint and rolls back the whole migration.
	_, err := tx.Exec(`INSERT INTO posts(id,project_id,task_id,parent,author,title,body,created)
 SELECT p.id,t.project_id,p.task_id,p.parent,p.author,p.title,p.body,p.created FROM old_task_posts p LEFT JOIN tasks t ON t.id=p.task_id;
 INSERT INTO forum_pins SELECT post_id,author FROM old_task_pins;
 DROP TABLE old_task_pins; DROP TABLE old_task_posts;`)
	return err
}

// Project scope is derived from the trusted task row for model actions, or
// from the project route for human actions. Only root posts can be targets.
func forumPin(tx *sql.Tx, project, post int64, author string, pin bool) error {
	var root int64
	if err := tx.QueryRow(`SELECT id FROM visible_posts WHERE project_id=? AND id=? AND parent IS NULL`, project, post).Scan(&root); err != nil {
		return err
	}
	if !pin {
		_, err := tx.Exec(`DELETE FROM forum_pins WHERE post_id=?`, post)
		return err
	}
	_, err := tx.Exec(`INSERT INTO forum_pins(post_id,author) VALUES(?,?) ON CONFLICT(post_id) DO NOTHING`, post, author)
	return err
}
func (a *App) pin(r *http.Request) (any, error) {
	var v struct {
		PostID int64 `json:"post_id"`
		Pinned *bool `json:"pinned"`
	}
	if decode(r, &v) != nil || v.PostID <= 0 || v.Pinned == nil {
		return nil, invalid("需要主题 ID 和置顶状态")
	}
	return true, transaction(a.db, func(tx *sql.Tx) error { return forumPin(tx, id(r), v.PostID, "我", *v.Pinned) })
}

func (a *App) deletePost(r *http.Request) (any, error) {
	var v struct {
		PostID int64 `json:"post_id"`
	}
	if decode(r, &v) != nil || v.PostID < 1 {
		return nil, invalid("需要有效的帖子 ID")
	}
	return true, transaction(a.db, func(tx *sql.Tx) error { return removeForumPost(tx, id(r), 0, v.PostID, "我") })
}

func validScope(scope string) bool {
	return scope == "" || scope == "all" || scope == "title" || scope == "body"
}
func postMatch(scope string) string {
	switch scope {
	case "title":
		return `p.parent IS NULL AND instr(lower(p.title),lower(:keyword))>0`
	case "body":
		return `instr(lower(p.body),lower(:keyword))>0`
	default:
		return `(instr(lower(p.title),lower(:keyword)) OR instr(lower(p.body),lower(:keyword)) OR instr(lower(p.author),lower(:keyword)))`
	}
}
func readForum(tx *sql.Tx, project int64, v arguments) (row, error) {
	const size = 8
	page := max(1, v.Page)
	rows, err := query(tx, `SELECT p.id,p.task_id,p.parent,coalesce(p.parent,p.id) AS thread_id,p.author,p.title,
 substr(p.body,max(1,instr(lower(p.body),lower(:keyword))-100),400) AS body,f.author AS pinned_by
 FROM visible_posts p LEFT JOIN forum_pins f ON f.post_id=p.id
 WHERE p.project_id=:project AND `+postMatch(v.Scope)+` ORDER BY f.post_id IS NOT NULL DESC,p.id DESC LIMIT 9 OFFSET :offset`,
		sql.Named("keyword", v.Query), sql.Named("project", project), sql.Named("offset", (page-1)*size))
	if err != nil {
		return nil, err
	}
	more := len(rows) > size
	if more {
		rows = rows[:size]
	}
	return row{"posts": rows, "page": page, "more": more}, nil
}
func readForumPost(tx *sql.Tx, project, post int64) (row, error) {
	posts, err := query(tx, `SELECT p.*,coalesce(p.parent,p.id) AS thread_id FROM visible_posts p WHERE p.project_id=? AND p.id=?`, project, post)
	if err != nil {
		return nil, err
	}
	if len(posts) == 0 {
		return nil, sql.ErrNoRows
	}
	return posts[0], nil
}
func (a *App) post(r *http.Request) (any, error) {
	var p struct {
		Title, Body string
		Parent      int64
		Task        int64 `json:"task_id"`
		Board       int64 `json:"board_id"`
	}
	if decode(r, &p) != nil || !text(p.Body, 12000) || len(p.Title) > 240 || p.Parent == 0 && !text(p.Title, 240) {
		return nil, invalid("帖子标题或内容无效")
	}
	project := id(r)
	var postID int64
	err := transaction(a.db, func(tx *sql.Tx) error {
		if p.Task != 0 {
			var source int64
			if err := tx.QueryRow(`SELECT project_id FROM tasks WHERE id=?`, p.Task).Scan(&source); err != nil {
				return err
			}
			if source != project {
				return invalid("任务不属于当前项目")
			}
		}
		var err error
		postID, err = publishForum(tx, project, p.Task, p.Parent, "我", p.Title, p.Body, false)
		if err == nil && p.Parent == 0 && p.Board != 0 {
			return setForumBoard(tx, project, postID, p.Board)
		}
		return err
	})
	return row{"id": postID}, err
}

func (a *App) createBoard(r *http.Request) (any, error) {
	var v struct{ Name string }
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	v.Name = strings.TrimSpace(v.Name)
	if !text(v.Name, 90) || strings.ContainsAny(v.Name, "\r\n\x00") || v.Name == "全部" || v.Name == "综合讨论" {
		return nil, invalid("请使用其他板块名称，最多 90 字节")
	}
	var board int64
	err := a.db.QueryRow(`INSERT INTO forum_boards(project_id,name) VALUES(?,?) ON CONFLICT DO NOTHING RETURNING id`, id(r), v.Name).Scan(&board)
	if err == sql.ErrNoRows {
		return nil, invalid("此项目已有同名板块")
	}
	return row{"id": board}, err
}

func setForumBoard(tx *sql.Tx, project, post, board int64) error {
	return changed(tx.Exec(`INSERT INTO forum_topics(post_id,board_id)
	SELECT id,nullif(?,0) FROM visible_posts WHERE id=? AND parent IS NULL AND project_id=? AND
	(?=0 OR EXISTS(SELECT 1 FROM forum_boards WHERE id=? AND project_id=?))
	ON CONFLICT(post_id) DO UPDATE SET board_id=excluded.board_id`, board, post, project, board, board, project))
}

func (a *App) updateTopic(r *http.Request) (any, error) {
	var v struct {
		Post   int64  `json:"post_id"`
		Board  *int64 `json:"board_id"`
		Locked *bool  `json:"locked"`
	}
	if decode(r, &v) != nil || v.Post <= 0 || (v.Board == nil) == (v.Locked == nil) {
		return nil, invalid("请选择要操作的主题与动作")
	}
	return true, transaction(a.db, func(tx *sql.Tx) error {
		if v.Board != nil {
			return setForumBoard(tx, id(r), v.Post, *v.Board)
		}
		return changed(tx.Exec(`INSERT INTO forum_topics(post_id,locked)
		SELECT id,? FROM visible_posts WHERE id=? AND project_id=? AND parent IS NULL
		ON CONFLICT(post_id) DO UPDATE SET locked=excluded.locked`, *v.Locked, v.Post, id(r)))
	})
}

// Page whole threads, not individual replies. Matching a reply includes its
// root and siblings. The same ordering is used in task and project views.
func (a *App) projectForum(r *http.Request) (any, error) {
	const pageSize = 20
	project := id(r)
	params := r.URL.Query()
	q := strings.TrimSpace(params.Get("q"))
	scope := params.Get("scope")
	page, pageErr := strconv.Atoi(params.Get("page"))
	if project <= 0 || !validScope(scope) || params.Get("page") != "" && pageErr != nil || len(q) > 512 || page < 0 || page > 1_000_000 {
		return nil, invalid("项目或搜索参数无效")
	}
	var total int
	var posts, members, boards []row
	board := -1
	if params.Has("board") {
		var err error
		board, err = strconv.Atoi(params.Get("board"))
		if err != nil || board < 0 {
			return nil, invalid("板块无效")
		}
	}
	err := transaction(a.db, func(tx *sql.Tx) error {
		var name string
		if err := tx.QueryRow(`SELECT name FROM projects WHERE id=?`, project).Scan(&name); err != nil {
			return err
		}
		var err error
		boards, err = query(tx, `WITH sections AS (
		 SELECT 0 AS id,'综合讨论' AS name UNION ALL SELECT id,name FROM forum_boards WHERE project_id=:project
		), counts AS (
		 SELECT coalesce(x.board_id,0) AS id,count(*) AS n FROM visible_posts p LEFT JOIN forum_topics x ON x.post_id=p.id WHERE p.project_id=:project AND p.parent IS NULL GROUP BY 1
		) SELECT s.id,s.name,coalesce(c.n,0) AS total FROM sections s LEFT JOIN counts c ON c.id=s.id ORDER BY s.id`, sql.Named("project", project))
		if err != nil {
			return err
		}
		threads := ` FROM visible_posts t WHERE t.project_id=:project AND t.parent IS NULL`
		args := []any{sql.Named("project", project)}
		if board >= 0 {
			threads += ` AND coalesce((SELECT board_id FROM forum_topics WHERE post_id=t.id),0)=:board`
			args = append(args, sql.Named("board", board))
		}
		if q != "" {
			threads += ` AND t.id IN (SELECT coalesce(p.parent,p.id) FROM visible_posts p WHERE p.project_id=:project AND ` + postMatch(scope) + `)`
			args = append(args, sql.Named("keyword", q))
		}
		if err := tx.QueryRow(`SELECT count(*)`+threads, args...).Scan(&total); err != nil {
			return err
		}
		members, err = forumRoster(tx, project)
		if err != nil {
			return err
		}
		posts, err = query(tx, `WITH roots AS (SELECT t.id`+threads+`
   ORDER BY EXISTS(SELECT 1 FROM forum_pins WHERE post_id=t.id) DESC,
    coalesce((SELECT max(id) FROM visible_posts WHERE project_id=t.project_id AND parent=t.id),t.id) DESC LIMIT :size OFFSET :offset)
   SELECT p.*,f.author AS pinned_by,m.presence,m.nickname,coalesce(x.board_id,0) AS board_id,coalesce(x.locked,0) AS locked FROM visible_posts p LEFT JOIN forum_pins f ON f.post_id=p.id
   LEFT JOIN forum_topics x ON x.post_id=coalesce(p.parent,p.id)
   LEFT JOIN forum_members m ON m.task_id=p.task_id AND m.name=p.author
   WHERE p.project_id=:project AND (p.id IN roots OR p.parent IN roots) ORDER BY p.id`, append(args, sql.Named("size", pageSize), sql.Named("offset", pageSize*page))...)
		return err
	})
	return row{"posts": posts, "members": members, "boards": boards, "total": total, "pages": (total + pageSize - 1) / pageSize, "more": (page+1)*pageSize < total}, err
}
