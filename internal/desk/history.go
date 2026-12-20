package desk

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"code-review-agent/internal/llm"
)

// Checkpoints contain the active context only. The append log is read-only
// evidence and must never be replayed to the provider on resume.
type historyEvent struct {
	Type     string        `json:"type"`
	Member   int           `json:"member"`
	Round    int           `json:"round"`
	Time     int64         `json:"time"`
	Method   string        `json:"method,omitempty"`
	Before   int           `json:"before,omitempty"`
	After    int           `json:"after,omitempty"`
	Messages []llm.Message `json:"messages,omitempty"`
}

func historyName(tid int64) string { return sessionName(tid) + "l" }

// a.mu serializes all members. An interrupted append beyond the checkpoint's
// committed offset is discarded before writing a replacement, never replayed.
func (a *App) appendHistory(r *reviewRun, i int, events ...historyEvent) error {
	if len(events) == 0 {
		return nil
	}
	s := r.live
	s.mu.Lock()
	offset := s.doc.HistoryBytes
	s.mu.Unlock()
	path := filepath.Join(a.sessionDir, historyName(r.task))
	flags := os.O_WRONLY
	if offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0600)
	if errors.Is(err, os.ErrExist) && offset == 0 {
		// A crash can leave just the first uncommitted write.
		if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() {
			f, err = os.OpenFile(path, os.O_WRONLY, 0)
		}
	}
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if end < offset {
		return invalid("会话历史缺失，已停止追加以保护原始记录")
	}
	if end > offset {
		if err = f.Truncate(offset); err != nil {
			return err
		}
		if _, err = f.Seek(offset, io.SeekStart); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	now := time.Now().Unix()
	for _, ev := range events {
		ev.Member = i
		ev.Round = r.sessions[i].round + 1
		ev.Time = now
		if err = enc.Encode(ev); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	end, err = f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.doc.HistoryBytes = end
	s.mu.Unlock()
	return nil
}

// Only archive new messages. Retained prefixes and recent tool pairs are not
// duplicated on every compression. Log the replacement middle at the marker.
func (a *App) recordCompression(r *reviewRun, i int, trace int64, cycle *contextCycle, after []llm.Message, inline bool) error {
	if trace == 0 || (!cycle.changed && !inline) {
		return nil
	}
	method := cycle.compression
	if cycle.trimmed {
		method += " 自动裁剪"
	}
	if inline {
		method += " 服务端内联压缩"
	}
	method = strings.TrimSpace(method)
	c := &r.sessions[i]
	before := cycle.original
	var events []historyEvent
	if c.logged < len(before) {
		events = append(events, historyEvent{Type: "messages", Messages: before[c.logged:]})
	}
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	old, newEnd := len(before), len(after)
	for old > prefix && newEnd > prefix && before[old-1] == after[newEnd-1] {
		old--
		newEnd--
	}
	events = append(events, historyEvent{Type: "compaction", Method: method, Before: len(before), After: len(after), Messages: after[prefix:newEnd]})
	if err := a.appendHistory(r, i, events...); err != nil {
		return err
	}
	c.logged = len(after)
	_, err := a.db.Exec(`UPDATE agent_turns SET compression=? WHERE task_id=? AND id=?`, method, r.task, trace)
	return err
}
func (a *App) sessionHistory(req *http.Request) (any, error) {
	tid := id(req)
	pos, _ := strconv.ParseInt(req.URL.Query().Get("offset"), 10, 64)
	if pos < 0 {
		return nil, invalid("无效历史偏移")
	}
	a.mu.Lock()
	var end int64
	err := a.db.QueryRow(`SELECT history_bytes FROM tasks WHERE id=? AND session_hash!=''`, tid).Scan(&end)
	if err != nil || pos > end {
		a.mu.Unlock()
		return nil, invalid("找不到会话或历史偏移无效")
	}
	if pos == end {
		a.mu.Unlock()
		return row{"events": []historyEvent{}, "more": false, "next": end}, nil
	}
	f, err := os.Open(filepath.Join(a.sessionDir, historyName(tid)))
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	reader := bufio.NewReader(io.NewSectionReader(f, pos, end-pos))
	var events []json.RawMessage
	start := pos
	for pos < end && len(events) < 16 && pos-start < 256<<10 {
		line, e := reader.ReadBytes('\n')
		if e != nil || !json.Valid(line) {
			return nil, invalid("会话历史不完整或偏移不在记录边界")
		}
		pos += int64(len(line))
		events = append(events, line)
	}
	return row{"events": events, "next": pos, "more": pos < end}, nil
}
func (a *App) stageHistory(tx *sql.Tx, tid int64, stage func(string) error) error {
	var size int64
	if err := tx.QueryRow(`SELECT history_bytes FROM tasks WHERE id=?`, tid).Scan(&size); err != nil {
		return err
	}
	if size == 0 {
		return nil
	}
	file := filepath.Join(a.sessionDir, historyName(tid))
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return invalid("会话历史文件异常")
	}
	return stage(file)
}
