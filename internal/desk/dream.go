package desk

import (
	"database/sql"
	"net/http"
	"strings"
)

// Dream builds an extractive read projection. Keep the original records and
// source IDs untouched. Only combine active memories.
func dreamTopic(tx *sql.Tx, title string, automatic bool) (int, error) {
	threshold := 2
	if automatic {
		var configured bool
		if err := tx.QueryRow(`SELECT model_id IS NOT NULL FROM dream_config WHERE id=1`).Scan(&configured); err != nil {
			return 0, err
		}
		if configured {
			return 0, nil
		}
		threshold = 3
	}
	notes, err := query(tx, `SELECT k.id,k.body FROM knowledge k LEFT JOIN dream_members m ON k.id=m.note_id
 WHERE k.kind='memory' AND k.state='active' AND trim(k.title)=trim(?) AND m.note_id IS NULL
 AND length(CAST(k.body AS blob))<=1200 ORDER BY k.id DESC LIMIT 32`, title)
	if err != nil || len(notes) < threshold {
		return 0, err
	}
	var body strings.Builder
	seen := map[string]bool{}
	ids := make([]int64, 0, len(notes))
	for _, note := range notes {
		var parts []string
		pending := map[string]bool{}
		for _, part := range strings.Split(strings.ReplaceAll(note["body"].(string), "\r\n", "\n"), "\n\n") {
			part = strings.Trim(part, "\n")
			if strings.TrimSpace(part) == "" || seen[part] || pending[part] {
				continue
			}
			pending[part] = true
			parts = append(parts, part)
		}
		addition := strings.Join(parts, "\n\n")
		if addition != "" && body.Len() > 0 {
			addition = "\n\n" + addition
		}
		// A consolidated record must fit the same injection limit as one note.
		if body.Len()+len(addition) > 1200 {
			continue
		}
		body.WriteString(addition)
		for _, part := range parts {
			seen[part] = true
		}
		ids = append(ids, note["id"].(int64))
	}
	if len(ids) < threshold {
		return 0, nil
	}
	root := ids[0]
	if _, err = tx.Exec(`INSERT INTO dreams(root,body,automatic,source_count) VALUES(?,?,?,?)`, root, body.String(), automatic, len(ids)); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err = tx.Exec(`INSERT INTO dream_members(note_id,root) VALUES(?,?)`, id, root); err != nil {
			return 0, err
		}
	}
	_, err = tx.Exec(`UPDATE terms SET body=? WHERE rowid=?`, terms(body.String(), 0), root)
	return len(ids), err
}
func (a *App) dream(_ *http.Request) (any, error) {
	var configured bool
	if err := a.db.QueryRow(`SELECT model_id IS NOT NULL FROM dream_config WHERE id=1`).Scan(&configured); err != nil {
		return nil, err
	}
	if configured {
		a.queueDream("manual")
		return row{"queued": true}, nil
	}
	groups, merged := 0, 0
	err := a.filesTransaction(func(tx *sql.Tx, j *fileJournal) error {
		topics, err := query(tx, `SELECT trim(k.title) AS topic FROM knowledge k LEFT JOIN dream_members m ON k.id=m.note_id
   WHERE k.kind='memory' AND k.state='active' AND m.note_id IS NULL GROUP BY trim(k.title) HAVING count(*)>=2`)
		if err != nil {
			return err
		}
		for _, t := range topics {
			n, err := dreamTopic(tx, t["topic"].(string), false)
			if err != nil {
				return err
			}
			if n > 0 {
				groups++
				merged += n
			}
		}
		return j.exportApproved(tx)
	})
	return row{"groups": groups, "merged": merged}, err
}
func (a *App) dreamSources(r *http.Request) (any, error) {
	return query(a.db, `SELECT k.* FROM knowledge k JOIN dream_members m ON m.note_id=k.id WHERE m.root=? ORDER BY k.id DESC`, id(r))
}
func (a *App) undoDream(r *http.Request) (any, error) {
	return true, a.filesTransaction(func(tx *sql.Tx, j *fileJournal) error {
		root := id(r)
		if err := changed(tx.Exec(`DELETE FROM dreams WHERE root=?`, root)); err != nil {
			return err
		}
		var body string
		if err := tx.QueryRow(`SELECT body FROM knowledge WHERE id=?`, root).Scan(&body); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE terms SET body=? WHERE rowid=?`, terms(body, 0), root); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE memory_paths SET digest='' WHERE note_id=?`, root); err != nil {
			return err
		}
		return j.exportApproved(tx)
	})
}
