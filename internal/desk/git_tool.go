package desk

import (
	"encoding/json"

	"code-review-agent/internal/llm"
)

// gitInspectTool is advertised only when the client reports that the task
// workspace is a Git work tree and git is available.
var gitInspectTool = llm.ToolDefinition{
	Type:        "function",
	Name:        "git_inspect",
	Description: "只读查询 Git 仓库状态、提交历史、diff、历史文件与 blame；不执行 checkout/reset/commit/push 等写入操作。action 默认 status。先用少量 log（如 limit 10）定位相关提交，再定向 show/diff；路径必须是工作区相对路径。结果过长会截断，请用 limit/skip/path 缩小范围。",
	Parameters: json.RawMessage(`{"type":"object","properties":{
		"action":{"type":"string","enum":["status","changed_files","diff","log","show","blame","branches","tags","tree","grep","rev_parse","merge_base"],"description":"默认 status。tree 列出历史树；grep 搜索历史文件内容；rev_parse 解析提交；merge_base 查询共同祖先。"},
		"base":{"type":"string","description":"diff/changed_files 起点；log 与 head 组成 base..head；merge_base 必填。"},
		"head":{"type":"string","description":"diff/changed_files/log/merge_base 的终点，默认 HEAD。"},
		"ref":{"type":"string","description":"log/show/blame/tree/grep/rev_parse 的引用，默认 commit 或 HEAD。"},
		"commit":{"type":"string","description":"ref 为空时使用的引用，与 ref 适用动作相同。"},
		"path":{"type":"string","description":"工作区相对路径；blame 必填；show 指定 path 时读取该历史文件（不能与 patch 同用）；follow 必须为单文件路径。"},
		"line_start":{"type":"integer","minimum":1,"description":"blame 起始行。"},
		"line_end":{"type":"integer","minimum":0,"description":"blame 结束行；小于 line_start 时按 line_start。"},
		"limit":{"type":"integer","minimum":1,"maximum":200,"description":"log 提交数，默认 50，最大 200。"},
		"skip":{"type":"integer","minimum":0,"description":"log 跳过前 N 条，用于分页。"},
		"author":{"type":"string","description":"log 作者过滤。"},
		"since":{"type":"string","description":"log 起始时间（Git 日期语法）。"},
		"until":{"type":"string","description":"log 截止时间（Git 日期语法）。"},
		"query":{"type":"string","description":"log 按字面量搜索提交消息；grep 按字面量搜索历史文件内容（必填）。"},
		"search":{"type":"string","description":"log 使用 -S 按字面量搜索改动内容的提交。"},
		"all":{"type":"boolean","description":"log 搜索所有引用（不能与 ref/base/follow 同用）；branches 包含远程跟踪分支。"},
		"follow":{"type":"boolean","description":"log 跟踪单个 path 的重命名历史；工作区必须为仓库根目录。"},
		"patch":{"type":"boolean","description":"log/show 包含 diff；show 指定 path 时不支持。"},
		"context":{"type":"integer","description":"diff 或 patch 的上下文行数，默认 0。"},
		"staged":{"type":"boolean","description":"diff/changed_files 仅暂存改动；优先于 unstaged/base。"},
		"unstaged":{"type":"boolean","description":"diff/changed_files 仅未暂存改动。"}
	},"additionalProperties":false}`),
}
