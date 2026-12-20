package llm

import (
	"context"
	"encoding/json"
)

type compactionKey struct{}
type compactionOption struct {
	Type      string `json:"type"`
	Threshold int    `json:"compact_threshold"`
}

func WithCompaction(ctx context.Context, threshold int) context.Context {
	if threshold <= 0 {
		return ctx
	}
	return context.WithValue(ctx, compactionKey{}, threshold)
}
func compactionOptions(ctx context.Context) []compactionOption {
	n, _ := ctx.Value(compactionKey{}).(int)
	if n <= 0 {
		return nil
	}
	return []compactionOption{{Type: "compaction", Threshold: n}}
}

// Preserve provider-owned fields verbatim, without projecting arbitrary output
// types into executable history. Ordinary text and tool calls use typed fields.
func (item *responsesOutputItem) UnmarshalJSON(b []byte) error {
	type plain responsesOutputItem
	if err := json.Unmarshal(b, (*plain)(item)); err != nil {
		return err
	}
	if item.Type == "configuration_update" {
		item.opaque = string(b)
	}
	if item.Type == "compaction" || item.Type == "reasoning" {
		var state struct {
			Encrypted string `json:"encrypted_content"`
		}
		if json.Unmarshal(b, &state) == nil && state.Encrypted != "" {
			item.opaque = string(b)
		}
	}
	return nil
}
func compactItems(prior []Message, items []responsesOutputItem) []Message {
	for _, item := range items {
		if item.opaque == "" {
			continue
		}
		switch item.Type {
		case "compaction":
			prior = []Message{{Type: item.Type, Content: item.opaque}}
		case "configuration_update":
			if len(prior) == 1 {
				prior = append(prior, Message{Type: item.Type, Content: item.opaque})
			}
		}
	}
	return prior
}
