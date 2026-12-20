package desk

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"code-review-agent/internal/llm"
)

type pythonTool struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Code        string          `json:"code"`
	Parameters  json.RawMessage `json:"parameters"`
	Revision    int             `json:"revision"`
}

var pythonName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)

func (p *pythonTool) validate() error {
	if !pythonName.MatchString(p.Name) || !text(p.Description, 800) || !text(p.Code, 24000) || p.Revision < 0 {
		return invalid("工具名称须为小写字母开头，可含数字下划线；代码最多 24000 字节")
	}
	if len(p.Parameters) == 0 {
		p.Parameters = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":true}`)
	}
	var shape struct {
		Type       string
		Properties map[string]json.RawMessage
	}
	if len(p.Parameters) > 8000 || json.Unmarshal(p.Parameters, &shape) != nil || shape.Type != "object" || len(shape.Properties) > 32 || strings.Contains(string(p.Parameters), `"$ref"`) {
		return invalid("参数必须是 object JSON Schema，最多 32 个属性，不支持外部引用")
	}
	return nil
}
func savePython(tx *sql.Tx, p pythonTool, author string) (row, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	if p.ID == 0 {
		if err := tx.QueryRow(`INSERT INTO python_tools(id,name,description,code,parameters,author) VALUES(`+nextRecordID("python_tools")+`,?,?,?,?,?) RETURNING id`, p.Name, p.Description, p.Code, string(p.Parameters), author).Scan(&p.ID); err != nil {
			return nil, invalid("工具名已存在或保存失败，请读取已有工具后带版本更新")
		}
		p.Revision = 1
	} else {
		if err := changed(tx.Exec(`UPDATE python_tools SET name=?,description=?,code=?,parameters=?,author=?,revision=revision+1,updated=unixepoch() WHERE id=? AND revision=?`, p.Name, p.Description, p.Code, string(p.Parameters), author, p.ID, p.Revision)); err != nil {
			return nil, invalid("工具版本已变化或不存在，请刷新后重试")
		}
		p.Revision++
	}
	return row{"id": p.ID, "revision": p.Revision, "name": p.Name, "available": "现在可用 use_python_tool 调用，不改变原生工具列表"}, nil
}
func (a *App) pythonTools(r *http.Request) (any, error) {
	if r.Method == http.MethodGet {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if page < 0 || page > 1000000 || len(q) > 512 {
			return nil, invalid("页码或搜索条件无效")
		}
		if r.URL.Query().Get("selection") == "1" {
			return query(a.db, `SELECT id,name,revision FROM python_tools WHERE instr(lower(name),lower(?)) OR instr(lower(description),lower(?)) ORDER BY id DESC`, q, q)
		}
		return listPython(a.db, q, page)
	}
	var p pythonTool
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	var result row
	err := transaction(a.db, func(tx *sql.Tx) error { var e error; result, e = savePython(tx, p, "我"); return e })
	return result, err
}
func (a *App) deletePython(r *http.Request) (any, error) {
	type version struct{ ID, Revision int64 }
	var v struct {
		version
		Confirm bool
		Items   []version
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if len(v.Items) == 0 && v.ID > 0 {
		v.Items = []version{v.version}
	} else if !v.Confirm || len(v.Items) == 0 || v.ID != 0 {
		return nil, invalid("请确认要删除的工具和版本")
	}
	return true, transaction(a.db, func(tx *sql.Tx) error {
		for _, p := range v.Items {
			if err := changed(tx.Exec(`DELETE FROM python_tools WHERE id=? AND revision=?`, p.ID, p.Revision)); err != nil {
				return invalid("工具版本已变化或不存在，本批次未删除，请重新选择")
			}
		}
		return nil
	})
}
func listPython(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, q string, page int) (row, error) {
	rows, err := query(db, `SELECT id,name,description,code,parameters,revision,author,updated FROM python_tools WHERE instr(lower(name),lower(?)) OR instr(lower(description),lower(?)) ORDER BY id DESC LIMIT 21 OFFSET ?`, q, q, page*20)
	if err != nil {
		return nil, err
	}
	more := len(rows) > 20
	if more {
		rows = rows[:20]
	}
	return row{"tools": rows, "more": more, "page": page}, nil
}
func (a *App) pythonIndex() (row, error) {
	rows, err := query(a.db, `SELECT id,name,substr(description,1,200) AS description,revision FROM python_tools ORDER BY id DESC LIMIT 21`)
	if err != nil {
		return nil, err
	}
	more := len(rows) > 20
	if more {
		rows = rows[:20]
	}
	return row{"tools": rows, "more": more, "note": "默认列最近 20 项，list_python_tools 搜索或翻页；use_python_tool 按 ID 调用"}, nil
}

var readTool = llm.ToolDefinition{Type: "function", Name: "read", Description: "在客户端读文件或目录。path 单路径，paths 可并行读 1–8 个路径，二选一。OMP 风格行选择器 :50-100、:50+100、:-60、逗号多段、:raw 精确输出。默认返回带行号文本，目录分页；截断时给 next_path。", Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"paths":{"type":"array","minItems":1,"maxItems":8,"items":{"type":"string"}}},"additionalProperties":false}`)}
var pythonToolDef = llm.ToolDefinition{Type: "function", Name: "python", Description: "在客户端项目目录直接调用外部 Python，非沙箱，可用 pathlib/os/re/json/math/ast/sqlite3/concurrent.futures 及客户端已安装的库。args 为 JSON 参数，print 输出结果。默认 30 秒，上限 120 秒；输出超过 256 KiB 明确截断。", Parameters: json.RawMessage(`{"type":"object","properties":{"code":{"type":"string"},"args":{},"timeout":{"type":"integer","minimum":1,"maximum":120}},"required":["code"],"additionalProperties":false}`)}
var usePythonTool = llm.ToolDefinition{Type: "function", Name: "use_python_tool", Description: "按 tool_id 使用全局自建工具，在客户端执行。调用前固定一个代码版本，执行中途不换代码；响应给出实际版本。args 为脚本参数，默认 30 秒，上限 120 秒。", Parameters: json.RawMessage(`{"type":"object","properties":{"tool_id":{"type":"integer","minimum":1},"args":{},"timeout":{"type":"integer","minimum":1,"maximum":120}},"required":["tool_id"],"additionalProperties":false}`)}
var savePythonTool = llm.ToolDefinition{Type: "function", Name: "save_python", Description: "编写并保存全局 Python 工具，现在即可用 use_python_tool 按 ID 调用。code 中用 args 获取参数。修改时传 id 和最新 revision；名称用小写字母数字下划线。无数量上限，请复用已有工具。", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"revision":{"type":"integer"},"name":{"type":"string"},"description":{"type":"string"},"code":{"type":"string"},"parameters":{"type":"object"}},"required":["name","description","code"],"additionalProperties":false}`)}
