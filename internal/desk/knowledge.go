package desk

import (
	"database/sql"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// unicode61 alone treats a Chinese sentence as one term. Add overlapping Han
// bigrams and split identifiers at punctuation and camel-case boundaries.
func terms(s string, limit int) string {
	var word strings.Builder
	var prev rune
	var words []string
	seen := map[string]bool{}
	add := func(t string) {
		if t != "" && len(t) <= 100 && (limit == 0 || !seen[t]) {
			words = append(words, t)
			if limit > 0 {
				seen[t] = true
			}
		}
	}
	flush := func() { add(word.String()); word.Reset() }
	for _, r := range s {
		if limit > 0 && len(words) >= limit {
			break
		}
		switch {
		case unicode.Is(unicode.Han, r):
			flush()
			if unicode.Is(unicode.Han, prev) {
				add(string([]rune{prev, r}))
			}
			add(string(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if unicode.IsUpper(r) && unicode.IsLower(prev) {
				flush()
			}
			word.WriteRune(unicode.ToLower(r))
		default:
			flush()
		}
		prev = r
	}
	flush()
	return strings.Join(words, " ")
}
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
func insertNote(tx *sql.Tx, kind, title, body string, source int64) error {
	if (kind != "skill" && kind != "memory") || !text(title, 240) || !text(body, 16000) {
		return invalid("知识类型、标题或正文无效")
	}
	state := "active"
	var k int64
	err := tx.QueryRow(`INSERT INTO knowledge(kind,title,body,source,state) VALUES(?,?,?,nullif(?,0),?) ON CONFLICT DO NOTHING RETURNING id`, kind, title, body, source, state).Scan(&k)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO terms(rowid,title,body) VALUES(?,?,?)`, k, terms(title, 0), terms(body, 0))
	if err == nil && kind == "memory" && state == "active" {
		_, err = dreamTopic(tx, title, true)
	}
	return err
}
func (a *App) note(r *http.Request) (any, error) {
	var v struct{ Kind, Title, Body string }
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.Kind == "memory" && secretInNote.MatchString(v.Title+" "+v.Body) {
		return nil, invalid("记忆中疑似含有凭据")
	}
	err := a.filesTransaction(func(tx *sql.Tx, j *fileJournal) error {
		if err := insertNote(tx, v.Kind, v.Title, v.Body, 0); err != nil {
			return err
		}
		if v.Kind == "memory" {
			return j.exportApproved(tx)
		}
		return nil
	})
	if err == nil && v.Kind == "memory" {
		a.queueDream("memory")
	}
	return true, err
}
func (a *App) moderate(r *http.Request) (any, error) {
	var v struct{ State string }
	if decode(r, &v) != nil || (v.State != "active" && v.State != "archived") {
		return nil, invalid("知识状态无效")
	}
	var kind, title string
	err := a.filesTransaction(func(tx *sql.Tx, j *fileJournal) error {
		if err := tx.QueryRow(`UPDATE knowledge SET state=? WHERE id=? AND state!='deleted' AND id NOT IN (SELECT note_id FROM dream_members) RETURNING kind,title`, v.State, id(r)).Scan(&kind, &title); err != nil {
			return err
		}
		if kind == "memory" {
			if v.State == "active" {
				if _, err := dreamTopic(tx, title, true); err != nil {
					return err
				}
			}
			return j.exportApproved(tx)
		}
		return nil
	})
	if err == nil && kind == "memory" && v.State == "active" {
		a.queueDream("memory")
	}
	return true, err
}
func (a *App) batchKnowledge(r *http.Request) (any, error) {
	var v struct {
		Kind  string  `json:"kind"`
		IDs   []int64 `json:"ids"`
		State string  `json:"state"`
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.Kind != "skill" || (v.State != "active" && v.State != "archived") || len(v.IDs) == 0 || len(v.IDs) > 500 {
		return nil, invalid("技能批量操作参数无效")
	}
	count := int64(0)
	err := transaction(a.db, func(tx *sql.Tx) error {
		for _, id := range v.IDs {
			res, err := tx.Exec(`UPDATE knowledge SET state=? WHERE id=? AND kind='skill'`, v.State, id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			count += n
		}
		return nil
	})
	return row{"count": count}, err
}
func (a *App) deleteKnowledge(r *http.Request) (any, error) {
	var v struct {
		Kind string  `json:"kind"`
		IDs  []int64 `json:"ids"`
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.Kind != "skill" || len(v.IDs) == 0 || len(v.IDs) > 500 {
		return nil, invalid("技能批量删除参数无效")
	}
	count := int64(0)
	err := transaction(a.db, func(tx *sql.Tx) error {
		for _, id := range v.IDs {
			if _, err := tx.Exec(`DELETE FROM recommendations WHERE knowledge_id=?`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM dream_members WHERE note_id=?`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM terms WHERE rowid=?`, id); err != nil {
				return err
			}
			res, err := tx.Exec(`DELETE FROM knowledge WHERE id=? AND kind='skill'`, id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			count += n
		}
		return nil
	})
	return row{"count": count}, err
}
func (a *App) knowledge(r *http.Request) (any, error) {
	q := r.URL.Query().Get("q")
	kind := r.URL.Query().Get("kind")
	if q != "" {
		return a.rank(kind, q, 50)
	}
	return query(a.db, `SELECT k.*,f.path,f.digest AS hash FROM visible_knowledge k LEFT JOIN memory_paths f ON f.note_id=k.id WHERE k.kind=? AND k.state!='deleted' ORDER BY k.state='pending' DESC,k.id DESC`, kind)
}
func (a *App) rank(kind, q string, n int) ([]row, error) {
	keys := strings.Fields(terms(q, 64))
	if len(keys) == 0 {
		return []row{}, nil
	}
	for i, k := range keys {
		keys[i] = `"` + k + `"`
	}
	return query(a.db, `SELECT k.*,f.path,f.digest AS hash,-bm25(terms,4,1) AS score FROM terms JOIN visible_knowledge k ON terms.rowid=k.id LEFT JOIN memory_paths f ON f.note_id=k.id WHERE terms MATCH ? AND k.state='active' AND k.kind=? AND (k.kind!='memory' OR f.note_id IS NOT NULL) ORDER BY score DESC,k.id DESC LIMIT ?`, strings.Join(keys, " OR "), kind, n)
}
func (a *App) recommend(tid int64, q string) ([]row, error) {
	var out = []row{}
	for _, kind := range []string{"skill", "memory"} {
		hits, err := a.rank(kind, q, 3)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if _, err = a.db.Exec(`INSERT OR IGNORE INTO recommendations(task_id,knowledge_id) VALUES(?,?)`, tid, h["id"]); err != nil {
				return nil, err
			}
			out = append(out, row{"kind": kind, "path": h["path"], "title": h["title"], "body": clip(h["body"].(string), 1200)})
		}
	}
	return out, nil
}
