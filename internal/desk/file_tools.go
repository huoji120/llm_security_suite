package desk

import (
	"encoding/json"

	"code-review-agent/internal/llm"
)

var listFilesTool = llm.ToolDefinition{
	Type:        "function",
	Name:        "list_files",
	Description: "列出工作区内文件和目录，返回工作区相对路径、是否目录和大小；按路径排序，结果在 data 数组中。默认跳过隐藏文件/目录，可用 include_hidden、root、pattern、max_depth 和 limit 过滤。",
	Parameters: json.RawMessage(`{"type":"object","properties":{
		"root":{"type":"string","description":"工作区相对根路径；省略为整个工作区。"},
		"pattern":{"type":"string","description":"按文件或目录基本名称匹配的 glob，不区分大小写。"},
		"max_depth":{"type":"integer","minimum":0,"description":"相对 root 的最大深度；0 或不填不限。"},
		"include_hidden":{"type":"boolean","description":"是否包含以点开头的隐藏文件/目录；默认 false。"},
		"limit":{"type":"integer","minimum":1,"maximum":5000,"description":"最多返回条目数；默认 500。"}
	},"additionalProperties":false}`),
}

var searchContentTool = llm.ToolDefinition{
	Type:        "function",
	Name:        "search_content",
	Description: "搜索工作区文本内容，返回 data 数组中的 path、line、column、snippet 命中。默认按普通字符串且不区分大小写搜索；正则需 mode=regex，模糊匹配用 mode=fuzzy。可用 root 限定目录、include 过滤文件 glob（支持 **，不区分大小写）、limit 限制命中数，默认跳过隐藏目录和大于 8 MiB 的文件。",
	Parameters: json.RawMessage(`{"type":"object","properties":{
		"query":{"type":"string","description":"搜索内容；优先使用此字段。默认普通字符串，正则必须指定 mode=regex。"},
		"keyword":{"type":"string","description":"query 为空时的备用内容。"},
		"text":{"type":"string","description":"query 为空时的备用内容。"},
		"content":{"type":"string","description":"query 为空时的备用内容。"},
		"needle":{"type":"string","description":"query 为空时的备用内容。"},
		"term":{"type":"string","description":"query 为空时的备用内容。"},
		"pattern":{"type":"string","description":"兼容参数：无搜索内容时作为正则 query；文件 glob 用于 include。"},
		"mode":{"type":"string","enum":["literal","regex","fuzzy"],"description":"搜索模式，默认 literal。"},
		"root":{"type":"string","description":"工作区相对搜索根目录；省略为整个工作区。"},
		"path":{"type":"string","description":"root 为空时的备用根路径。"},
		"dir":{"type":"string","description":"root 为空时的备用根路径。"},
		"directory":{"type":"string","description":"root 为空时的备用根路径。"},
		"include":{"type":"string","description":"文件 glob 或逗号/分号分隔模式，支持 **，相对搜索根。"},
		"includes":{"type":"array","items":{"type":"string"},"description":"附加文件 glob 列表。"},
		"file_pattern":{"type":"string","description":"include 为空时的备用文件模式。"},
		"file_patterns":{"type":"array","items":{"type":"string"},"description":"includes 为空时的备用文件模式列表。"},
		"limit":{"type":"integer","minimum":1,"maximum":1000,"description":"最多命中数；默认 100。"},
		"case_insensitive":{"type":"boolean","description":"默认 true。"},
		"case_sensitive":{"type":"boolean","description":"true 时强制区分大小写。"}
	},"additionalProperties":false}`),
}
