package reviewclient

import (
	"context"

	"code-review-agent/internal/gitquery"
)

func (c *Client) gitInspect(ctx context.Context, dir string, v gitquery.Args) any {
	res, err := gitquery.Run(ctx, dir, v)
	if err != nil {
		out := map[string]any{"ok": false, "error": err.Error(), "action": res.Action}
		if len(res.Command) > 0 {
			out["command"] = res.Command
		}
		if res.Output != "" {
			out["output"] = res.Output
		}
		return out
	}
	out := map[string]any{"ok": true, "action": res.Action}
	if len(res.Command) > 0 {
		out["command"] = res.Command
	}
	if len(res.Files) > 0 {
		out["files"] = res.Files
	}
	if res.Output != "" {
		out["output"] = res.Output
	}
	if res.Truncated {
		out["truncated"] = true
		out["note"] = "Git 输出超过 256 KiB 已截断，请缩小 path/ref 范围或使用 limit/skip"
	}
	return out
}
