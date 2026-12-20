package desk

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"code-review-agent/internal/llm"
	wire "code-review-agent/internal/reviewwire"
)

type toolBuffer struct{ id, tool, body string }
type bufferArgs struct {
	ID     string `json:"buffer_id"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Query  string `json:"query"`
}

var bufferTool = llm.ToolDefinition{Type: "function", Name: "read_buffer", Description: "超过 32768 字节才进入缓冲，保留自己最近 4 个超长工具结果。按 next_offset 继续读，offset 是 UTF-8 字节偏移，limit 默认及上限 32768。query 可搜索原文并返回命中位置和上下文。任务或服务结束后失效，勿把预览当全文。", Parameters: json.RawMessage(`{"type":"object","properties":{"buffer_id":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":32768},"query":{"type":"string"}},"required":["buffer_id"],"additionalProperties":false}`)}

func bufferSlice(body string, start, end int) (string, int) {
	for start > 0 && start < len(body) && !utf8.RuneStart(body[start]) {
		start--
	}
	for end < len(body) && end > start && !utf8.RuneStart(body[end]) {
		end--
	}
	return body[start:end], end
}
func (s *conversation) bound(tool, body string) string {
	if len(body) <= wire.MaxToolOutput || tool == "read_buffer" {
		return body
	}
	b := toolBuffer{id: token(), tool: tool, body: body}
	if len(s.buffers) == 4 {
		s.buffers = append(s.buffers[:0], s.buffers[1:]...)
	}
	s.buffers = append(s.buffers, b)
	preview, end := bufferSlice(body, 0, wire.MaxToolOutput)
	return encode(row{"buffer_id": b.id, "tool": tool, "total_bytes": len(body), "preview": preview, "next_offset": end, "eof": false, "note": "完整结果在本 Agent 内存中，使用 read_buffer 按偏移继续或 query 搜索；保留最近 4 个超长结果"})
}
func (s *conversation) readBuffer(v bufferArgs) row {
	for _, b := range s.buffers {
		if b.id != v.ID {
			continue
		}
		start := min(v.Offset, len(b.body))
		for start > 0 && start < len(b.body) && !utf8.RuneStart(b.body[start]) {
			start--
		}
		limit := v.Limit
		if limit == 0 {
			limit = wire.MaxToolOutput
		}
		if v.Query != "" {
			matches := []row{}
			pos := start
			for len(matches) < 20 && pos < len(b.body) {
				n := strings.Index(b.body[pos:], v.Query)
				if n < 0 {
					pos = len(b.body)
					break
				}
				hit := pos + n
				preview, _ := bufferSlice(b.body, max(0, hit-60), min(len(b.body), hit+len(v.Query)+100))
				matches = append(matches, row{"offset": hit, "preview": preview})
				pos = hit + len(v.Query)
			}
			return row{"matches": matches, "next_offset": pos, "eof": pos >= len(b.body), "total_bytes": len(b.body)}
		}
		text, end := bufferSlice(b.body, start, min(len(b.body), start+limit))
		if end == start && start < len(b.body) {
			// A very small requested page must still advance by one rune.
			_, n := utf8.DecodeRuneInString(b.body[start:])
			end = start + n
			text = b.body[start:end]
		}
		return row{"content": text, "offset": start, "next_offset": end, "eof": end >= len(b.body), "total_bytes": len(b.body)}
	}
	return row{"error": "缓冲区不存在、已过期或属于其他 Agent，请重新读取原始来源"}
}
