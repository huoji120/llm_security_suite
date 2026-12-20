package reviewclient

import (
	"code-review-agent/internal/filequery"
)

func (c *Client) listFiles(dir string, v filequery.ListArgs) any {
	entries, truncated, err := filequery.List(dir, v)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if entries == nil {
		entries = []filequery.Entry{}
	}
	out := map[string]any{"ok": true, "data": entries}
	if truncated {
		out["truncated"] = true
	}
	return out
}

func (c *Client) searchContent(dir string, v filequery.SearchArgs) any {
	hits, truncated, err := filequery.Search(dir, v)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if hits == nil {
		hits = []filequery.Hit{}
	}
	out := map[string]any{"ok": true, "data": hits}
	if truncated {
		out["truncated"] = true
	}
	return out
}
