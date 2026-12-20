package reviewwire

import (
	"encoding/json"
	"errors"
	"strings"

	"code-review-agent/internal/filequery"
	"code-review-agent/internal/gitquery"
)

const MaxToolOutput = 32 << 10

type RemoteCommand struct {
	ID        string
	Tool      string
	Arguments json.RawMessage
}
type RemoteResult struct {
	ID     string
	Output json.RawMessage
}

type ReadArgs struct {
	Path  string   `json:"path,omitempty"`
	Paths []string `json:"paths,omitempty"`
}
type PythonArgs struct {
	Code    string          `json:"code,omitempty"`
	ToolID  int64           `json:"tool_id,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Timeout int             `json:"timeout,omitempty"`
}

func DecodeTool(tool string, raw string) (any, error) {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	switch tool {
	case "read":
		var v ReadArgs
		if d.Decode(&v) != nil || (v.Path != "") == (len(v.Paths) > 0) {
			return nil, errors.New("read 需要 path 或 paths 二选一")
		}
		if v.Path != "" {
			v.Paths = []string{v.Path}
		}
		if len(v.Paths) > 8 {
			return nil, errors.New("每次最多 8 个路径")
		}
		for _, p := range v.Paths {
			if strings.TrimSpace(p) == "" || len(p) > 4096 {
				return nil, errors.New("路径无效")
			}
		}
		return v, nil
	case "python":
		var v PythonArgs
		if d.Decode(&v) != nil || v.Timeout < 0 || v.Timeout > 120 || (v.Code != "") == (v.ToolID > 0) || len(v.Code) > 24000 || len(v.Args) > 8000 {
			return nil, errors.New("python 需要 code 或 tool_id 二选一，最多运行 120 秒")
		}
		return v, nil
	case "git_inspect":
		return gitquery.Decode(raw)
	case "list_files":
		return filequery.DecodeList(raw)
	case "search_content":
		return filequery.DecodeSearch(raw)
	}
	return nil, errors.New("未知远程工具")
}
