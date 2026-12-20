package desk

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"code-review-agent/internal/filequery"
	"code-review-agent/internal/gitquery"
	"code-review-agent/internal/llm"
)

const reviewBodyLimit = 64 << 10

func argumentLimit(name string) int {
	switch name {
	case "submit_review":
		return 6*reviewBodyLimit + 2048
	case "submit_finding":
		return 160 << 10
	}
	return 32000
}

// Keep only a structural diagnosis, never echo raw model output or provider
// error payloads into the correction prompt, task status or event log.
func protocolReason(err error, calls []llm.FunctionCall) string {
	var bad *llm.ToolProtocolError
	if errors.As(err, &bad) {
		switch bad.Kind {
		case "arguments must be a complete JSON object":
			var syntax *json.SyntaxError
			if errors.As(bad.Err, &syntax) {
				return fmt.Sprintf("工具参数 JSON 无效，错误位于字节 %d", syntax.Offset)
			}
			return "工具参数必须是完整的 JSON 对象"
		case "duplicate call_id":
			return "同批调用的 call_id 重复"
		case "missing call_id":
			return "模型未提供 call_id"
		case "missing function name":
			return "模型未提供工具名称"
		case "conflicting function arguments in stream":
			return "工具的流式增量与最终参数不一致"
		case "conflicting function identity in stream", "argument delta item_id mismatch":
			return "流式工具调用标识冲突"
		default:
			return "模型工具协议错误：" + clip(bad.Kind, 120)
		}
	}
	if len(calls) == 0 {
		return "模型未返回原生工具调用"
	}
	if len(calls) > 8 {
		return "一次响应最多允许 8 个工具调用"
	}
	for i, c := range calls {
		if len(c.Arguments) > argumentLimit(c.Name) {
			return fmt.Sprintf("第 %d 个工具参数超过 %d 字节", i+1, argumentLimit(c.Name))
		}
		if c.Name == "submit_finding" {
			var d findingDraft
			dec := json.NewDecoder(strings.NewReader(c.Arguments))
			dec.DisallowUnknownFields()
			if dec.Decode(&d) != nil || d.validate() != nil {
				return "submit_finding 需要 title、severity(high/medium/low)、path、非空 cause(成因)、chain(链路)、evidence，并给出完整 JSON 参数"
			}
			continue
		}
		if c.Name == "withdraw_finding" {
			var w struct {
				FindingID int64  `json:"finding_id"`
				Reason    string `json:"reason"`
			}
			if json.NewDecoder(strings.NewReader(c.Arguments)).Decode(&w) != nil || w.FindingID <= 0 || !text(w.Reason, 2000) {
				return "withdraw_finding 需要 finding_id 和非空 reason"
			}
			continue
		}
		if c.Name == "git_inspect" {
			if _, err := gitquery.Decode(c.Arguments); err != nil {
				return "git_inspect 参数无效：" + clip(err.Error(), 160)
			}
			continue
		}
		if c.Name == "list_files" {
			if _, err := filequery.DecodeList(c.Arguments); err != nil {
				return "list_files 参数无效：" + clip(err.Error(), 160)
			}
			continue
		}
		if c.Name == "search_content" {
			if _, err := filequery.DecodeSearch(c.Arguments); err != nil {
				return "search_content 参数无效：" + clip(err.Error(), 160)
			}
			continue
		}
		if c.Name != "submit_review" {
			continue
		}
		if i != len(calls)-1 {
			return "submit_review 必须是批次最后一个调用"
		}
		var fields map[string]json.RawMessage
		var v arguments
		if json.Unmarshal([]byte(c.Arguments), &fields) != nil || json.Unmarshal([]byte(c.Arguments), &v) != nil || len(fields) != 2 || strings.TrimSpace(v.Title) == "" || strings.TrimSpace(v.Body) == "" {
			return "submit_review 仅接受非空 title、body 两个字符串"
		}
		if len(v.Body) > reviewBodyLimit || len(v.Title) > 240 {
			return fmt.Sprintf("submit_review 标题 %d/240 字节，正文 %d/%d 字节，请精简后提交", len(v.Title), len(v.Body), reviewBodyLimit)
		}
	}
	return "工具参数、顺序或成员权限不符，或 call_id 已在历史中使用"
}
