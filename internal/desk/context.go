package desk

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"code-review-agent/internal/llm"
)

// Every section starts with the original system and user messages. Only the
// middle may change; the last complete tool batches (including parallel calls)
// and any newer assistant response are always copied verbatim.
const pinnedMessages = 2

func recentStart(h []llm.Message, keep int) int {
	if len(h) <= pinnedMessages {
		return len(h)
	}
	start := len(h)
	batches := 0
	answers := 0
	answerStart := len(h)
	for i := len(h) - 1; i >= pinnedMessages; i-- {
		m := h[i]
		if m.Role == llm.RoleAssistant && answers < keep {
			answers++
			answerStart = i
		}
		if m.Type != "function_call" || h[i-1].Type == "function_call" {
			continue
		}
		batches++
		start = i
		for start > pinnedMessages && (h[start-1].Type == "reasoning" || h[start-1].Role == llm.RoleAssistant) {
			start--
		}
		if batches >= keep {
			break
		}
	}
	if batches == 0 {
		start = answerStart
		for start > pinnedMessages && h[start-1].Type == "reasoning" {
			start--
		}
	}
	if start == len(h) {
		return len(h) - 1
	}
	return start
}

// Convert retired pairs to inert evidence before touching any result text.
// This prevents orphan tool outputs and never edits executable arguments.
func trimStage(old []llm.Message, stage int, target int64) []llm.Message {
	if len(old) == 0 {
		return old
	}
	var out []llm.Message
	var names map[string]string
	for j, m := range old {
		drop := false
		original := m
		switch stage {
		case 0:
			drop = m.Type == "reasoning"
			m.Reasoning = ""
			if m.Role == llm.RoleAssistant && strings.Contains(m.Content, "<think>") {
				m.Content = withoutThinking(m.Content)
				drop = strings.TrimSpace(m.Content) == ""
			}
		case 1:
			if m.Type == "function_call" {
				if names == nil {
					names = map[string]string{}
				}
				names[m.CallID] = m.Name
				drop = true
				if m.Content != "" {
					m = llm.Message{Role: llm.RoleAssistant, Content: m.Content}
					drop = false
				}
			} else if m.Type == "function_call_output" && names[m.CallID] != "" {
				m = llm.Message{Role: llm.RoleTool, Name: names[m.CallID], Content: "[历史结果 · " + names[m.CallID] + "] " + m.Content}
			}
		case 2:
			if m.Role == llm.RoleTool && len(m.Content) > 512 {
				m.Content = clip(m.Content, 448) + "\n[旧工具输出已裁剪]"
			}
		case 3:
			drop = m.Role == llm.RoleTool
		case 4:
			// Last resort: retire obsolete prose, not summaries, pins or native pairs.
			drop = m.Type == "" && m.Name != "context_summary" && m.Role != llm.RoleSystem
		}
		if !drop && m == original && out == nil {
			continue
		}
		if out == nil {
			out = make([]llm.Message, 0, len(old))
			out = append(out, old[:j]...)
		}
		if !drop {
			out = append(out, m)
		}
		if stage >= 2 && target > 0 {
			target -= int64(len(original.Content) - len(m.Content))
			if drop {
				target -= int64(len(m.Content))
			}
			if target <= 0 {
				return append(out, old[j+1:]...)
			}
		}
	}
	if out == nil {
		return old
	}
	return out
}
func withoutThinking(text string) string {
	var b strings.Builder
	for {
		before, tail, ok := strings.Cut(text, "<think>")
		b.WriteString(before)
		if !ok {
			break
		}
		_, text, ok = strings.Cut(tail, "</think>")
		if !ok {
			break
		}
	}
	return b.String()
}
func replaceMiddle(h []llm.Message, cut int, middle []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, pinnedMessages+len(middle)+len(h)-cut)
	out = append(out, h[:pinnedMessages]...)
	out = append(out, middle...)
	return append(out, h[cut:]...)
}
func overflow(err error) bool {
	return errors.Is(err, llm.ErrContextOverflow) || errors.Is(err, llm.ErrModelWindow)
}

type historyCompressor interface {
	CompactHistory(context.Context, []llm.Message, bool, int) ([]llm.Message, error)
}

// At most two summarizers and five strictly ordered trimming stages can be
// attempted for a turn. No retry loop is driven by the occupancy alone.
type contextCycle struct {
	run                           *reviewRun
	index                         int
	session                       *conversation
	defs                          []llm.ToolDefinition
	original, history             []llm.Message
	size                          int64
	method, stage                 int
	changed, trimChecked, trimmed bool
	compression                   string
}

func (r *reviewRun) cycle(i int, defs []llm.ToolDefinition) *contextCycle {
	s := &r.sessions[i]
	return &contextCycle{run: r, index: i, session: s, defs: defs, original: s.history, history: s.history, size: llm.EstimateInput(s.history, defs)}
}
func (c *contextCycle) log(action string) {
	s := c.run.live
	s.mu.Lock()
	defer s.mu.Unlock()
	s.event(c.index, action)
}
func (c *contextCycle) use(candidate []llm.Message) bool {
	size := llm.EstimateInput(candidate, c.defs)
	if size >= c.size {
		return false
	}
	c.history = candidate
	c.size = size
	c.changed = true
	return true
}
func (c *contextCycle) trim(target int64, oneStep bool) bool {
	c.trimChecked = true
	before := c.size
	for c.stage < 5 && c.size > target {
		stage := c.stage
		c.stage++
		cut := recentStart(c.history, max(1, c.run.policy.Keep))
		if cut <= pinnedMessages {
			break
		}
		middle := c.history[pinnedMessages:cut]
		next := trimStage(middle, stage, (c.size-target)*4)
		if len(next) > 0 && &next[0] == &middle[0] {
			continue
		}
		if c.use(replaceMiddle(c.history, cut, next)) {
			c.trimmed = true
			if oneStep {
				break
			}
		}
	}
	return before > c.size
}
func (c *contextCycle) compress() (bool, error) {
	r := c.run
	client, ok := r.model.(historyCompressor)
	if !ok {
		return false, nil
	}
	cut := recentStart(c.original, max(1, r.policy.Keep))
	if cut <= pinnedMessages {
		return false, nil
	}
	old := c.original[pinnedMessages:cut]
	// A previous opaque summary stays opaque. A client summary is folded into
	// the next one, but is not itself a reason to start another compression.
	lastState := 0
	for lastState < len(old) && (old[lastState].Type == "compaction" || old[lastState].Type == "configuration_update") {
		lastState++
	}
	if len(old) == lastState || len(old) == lastState+1 && old[lastState].Name == "context_summary" {
		return false, nil
	}
	for c.method < 2 {
		server := (c.method == 0) == (r.policy.First == "server")
		c.method++
		if server && r.chat {
			continue
		}
		name := "客户端总结"
		input := old[lastState:]
		if server {
			name = "服务端压缩"
			input = c.original[:cut]
		}
		limit := min(2048, max(64, r.modelWindow()/8), max(64, int(llm.EstimateInput(old, nil)/2)))
		// Independent of the active model turn: no response ID, tools or inline
		// compaction. All usage still counts against the shared job budget.
		r.live.mu.Lock()
		part := r.live.doc.Members[c.index].Part
		r.live.mu.Unlock()
		ctx, _ := r.live.begin(r.ctx, r.meter, c.index, part, c.session.round)
		c.log(name + "中")
		summary, err := client.CompactHistory(ctx, input, server, limit)
		if r.ctx.Err() != nil {
			return false, context.Cause(r.ctx)
		}
		if err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "insufficient_quota") || strings.Contains(msg, "billing") || strings.Contains(msg, "余额不足") || strings.Contains(msg, "status 402") {
				return false, err
			}
			c.log(name + "失败，尝试下一方案")
			continue
		}
		if !server && lastState > 0 {
			summary = append(append([]llm.Message(nil), old[:lastState]...), summary...)
		}
		if len(summary) > 0 && c.use(replaceMiddle(c.original, cut, summary)) {
			c.compression = name
			c.stage = 0
			c.trimmed = false
			return true, nil
		}
		c.log(name + "未缩短上下文，尝试下一方案")
	}
	return false, nil
}
func (c *contextCycle) prepare() error {
	r := c.run
	p := r.policy
	window := r.modelWindow()
	if len(c.history) < pinnedMessages || c.history[0].Role != llm.RoleSystem || c.history[1].Role != llm.RoleUser {
		return invalid("会话缺少原始系统或用户提示词")
	}
	if window <= 0 {
		return nil
	}
	occupied := max(c.size, c.session.observed)
	threshold := int64(p.threshold(window))
	trimAt := int64(percentTokens(window, p.TrimPercent))
	due := trimAt > 0 && occupied >= trimAt && occupied >= c.session.nextTrim
	// Token counts reported by the provider may exceed the byte estimate.
	// Translate the required saving into a target in our local estimate.
	target := max(int64(0), c.size-(occupied-trimAt+1))
	if due && (threshold == 0 || trimAt < threshold) {
		c.trim(target, false)
		if c.changed {
			occupied = c.size
		}
	}
	if threshold > 0 && occupied >= threshold {
		if _, err := c.compress(); err != nil {
			return err
		}
	}
	if due && !c.trimChecked && (!c.changed || c.size >= trimAt) {
		if c.changed {
			target = trimAt - 1
		}
		c.trim(target, false)
	}
	return nil
}
func (c *contextCycle) recover() error {
	// A real overflow bypasses the normal interval. Try compacting the original
	// old evidence first; a subsequent refusal must still yield a smaller input.
	if reduced, err := c.compress(); err != nil {
		return err
	} else if reduced {
		return nil
	}
	if c.trim(0, true) {
		return nil
	}
	return invalid("上下文不足：没有可继续裁剪的旧内容，系统提示、首条用户消息及最近完整轮次已保留。请增大窗口或减小单段输入")
}
func (c *contextCycle) commit() {
	if c.trimChecked {
		// Arm the interval even on a no-op. Only accepted requests advance it.
		baseline := c.size
		if !c.changed {
			baseline = max(baseline, c.session.observed)
		}
		c.session.nextTrim = baseline + int64(percentTokens(c.run.modelWindow(), c.run.policy.TrimInterval))
	} else if c.changed {
		c.session.nextTrim = 0
	}
	if !c.changed {
		return
	}
	s := c.session
	keep := make(map[string]bool)
	for _, m := range c.history {
		if m.Type == "function_call" {
			keep[m.CallID] = true
		}
	}
	for _, m := range c.original {
		if m.Type == "function_call" && !keep[m.CallID] {
			s.retired = append(s.retired, m.CallID)
		}
	}
	s.previousID = ""
	s.deltaAt = 0
	s.observed = 0
	s.history = c.history
	live := c.run.live
	live.mu.Lock()
	defer live.mu.Unlock()
	m := &live.doc.Members[c.index]
	if c.compression != "" {
		if c.compression == "客户端总结" {
			m.Summaries++
		} else {
			m.Compactions++
		}
	}
	if c.trimmed {
		m.Trims++
	}
	operation := c.compression
	if c.trimmed {
		operation += " 自动裁剪"
	}
	live.event(c.index, fmt.Sprintf("%s · 历史重建 %d → %d Token（估算）", strings.TrimSpace(operation), llm.EstimateInput(c.original, c.defs), c.size))
}
