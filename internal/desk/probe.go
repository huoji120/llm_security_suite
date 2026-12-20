package desk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"code-review-agent/internal/config"
	"code-review-agent/internal/llm"
)

// A stored credential cannot be redirected to a draft endpoint or model.
func (a *App) testModel(r *http.Request) (any, error) {
	var v struct {
		parameters
		SavedID                                int64 `json:"saved_id"`
		Model, Endpoint, Key, Protocol, Effort string
		Stream                                 bool
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.SavedID > 0 {
		var env string
		if err := a.db.QueryRow(`SELECT endpoint,model,protocol,api_key,key_env FROM models WHERE id=?`, v.SavedID).Scan(&v.Endpoint, &v.Model, &v.Protocol, &v.Key, &env); err != nil {
			return nil, err
		}
		if v.Key == "" {
			v.Key = os.Getenv(env)
		}
	}
	base, err := modelBase(v.Endpoint)
	if err != nil {
		return nil, err
	}
	v.Model = strings.TrimSpace(v.Model)
	v.Key = strings.TrimSpace(v.Key)
	if !text(v.Model, 256) || !text(v.Key, 4096) || strings.ContainsAny(v.Key, "\r\n") || v.Protocol != "responses" && v.Protocol != "chat" {
		return nil, invalid("请检查模型 ID、API Key 和接口协议")
	}
	if err = v.defaults(v.Model, base); err != nil {
		return nil, err
	}
	if v.Effort == "" {
		v.Effort = "high"
	}
	effort := config.NormalizeEffort(v.Effort)
	if effort == "" {
		return nil, invalid("推理强度无效")
	}
	cfg := config.OpenAIConfig{BaseURL: base, APIKey: v.Key, Model: v.Model, APIInterface: v.Protocol, MaxOutputTokens: min(512, *v.Output), MaxContextTokens: *v.Context, Temperature: *v.Temperature, TopP: *v.TopP, Stream: v.Stream, TimeoutSeconds: 30, ReasoningEffort: effort, Thinking: &config.ThinkingConfig{Type: "enabled"}}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var usage llm.UsageUpdate
	ctx = llm.WithUsageObserver(ctx, func(u llm.UsageUpdate) { usage = u })
	start := time.Now()
	if err = llm.ProbeToolCall(ctx, cfg); err != nil {
		switch {
		case errors.Is(err, llm.ErrToolProtocol):
			return nil, invalid("模型未返回有效的原生工具调用，请检查协议、流式设置和工具支持")
		case errors.Is(err, llm.ErrIncompleteGeneration):
			return nil, invalid("测试输出未完成，请检查输出上限或降低推理强度")
		case errors.Is(err, llm.ErrContextOverflow):
			return nil, invalid("模型拒绝测试请求的上下文长度")
		case strings.HasPrefix(err.Error(), "openai status 404:"):
			return nil, invalid("未找到接口或模型（404），请检查 Base URL、协议和模型 ID")
		case strings.HasPrefix(err.Error(), "openai status 400:"), strings.HasPrefix(err.Error(), "openai status 422:"):
			return nil, invalid("服务拒绝生成参数，请检查模型 ID、推理强度和原生工具支持")
		}
		return nil, modelFailure(err)
	}
	return row{"elapsed_ms": time.Since(start).Milliseconds(), "tokens": usage.TotalTokens, "estimated": usage.Estimated}, nil
}

// Explicit, short synthetic test only. A successful HTTP status alone does
// not establish support: some gateways silently remove unknown parameters.
func (a *App) probeCompaction(r *http.Request) (any, error) {
	var v struct {
		Endpoint, Key, Model string
		SavedID              int64 `json:"saved_id"`
		Threshold            int
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.SavedID > 0 {
		var env string
		if err := a.db.QueryRow(`SELECT endpoint,api_key,key_env,model FROM models WHERE id=? AND protocol='responses'`, v.SavedID).Scan(&v.Endpoint, &v.Key, &env, &v.Model); err != nil {
			return nil, err
		}
		if v.Key == "" {
			v.Key = os.Getenv(env)
		}
	}
	base, err := modelBase(v.Endpoint)
	if err != nil {
		return nil, err
	}
	if !text(v.Model, 256) || !text(v.Key, 4096) || v.Threshold <= 0 || v.Threshold > maxContext {
		return nil, invalid("请先配置模型、密钥和有效的压缩阈值")
	}
	payload := row{"model": v.Model, "input": "Reply OK.", "max_output_tokens": 16, "stream": false, "store": false, "context_management": []row{{"type": "compaction", "compact_threshold": v.Threshold}}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/responses", bytes.NewBufferString(encode(payload)))
	if err != nil {
		return nil, invalid("无效 API 地址")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(v.Key))
	res, err := catalogHTTP.Do(req)
	if err != nil {
		return nil, invalid("压缩探测未完成，请检查连接或稍后重试")
	}
	defer res.Body.Close()
	var result struct {
		Status            string
		Error             struct{ Message, Param, Code string }
		ContextManagement []struct {
			Type      string
			Threshold int `json:"compact_threshold"`
		} `json:"context_management"`
		Output []struct {
			Type    string
			Content string `json:"encrypted_content"`
		}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
		return nil, invalid("压缩探测未返回兼容的 JSON")
	}
	if res.StatusCode == 400 || res.StatusCode == 422 {
		s := strings.ToLower(result.Error.Message + " " + result.Error.Param + " " + result.Error.Code)
		if strings.Contains(s, "context_management") && (strings.Contains(s, "not supported") || strings.Contains(s, "unsupported") || strings.Contains(s, "unknown_parameter") || strings.Contains(s, "unknown parameter") || strings.Contains(s, "extra_forbidden")) {
			if v.SavedID > 0 {
				if _, err := a.db.Exec(`DELETE FROM inline_support WHERE model_id=?`, v.SavedID); err != nil {
					return nil, err
				}
			}
			return row{"supported": false}, nil
		}
	}
	if res.StatusCode != 200 || result.Status != "completed" && result.Status != "incomplete" {
		return nil, invalid("服务未确认压缩能力，请检查模型权限和阈值")
	}
	confirmed := func() (any, error) {
		if v.SavedID > 0 {
			if _, err := a.db.Exec(`INSERT OR IGNORE INTO inline_support(model_id) VALUES(?)`, v.SavedID); err != nil {
				return nil, err
			}
		}
		return row{"supported": true}, nil
	}
	for _, m := range result.ContextManagement {
		if m.Type == "compaction" && m.Threshold == v.Threshold {
			return confirmed()
		}
	}
	for _, item := range result.Output {
		if item.Type == "compaction" && item.Content != "" {
			return confirmed()
		}
	}
	return row{"supported": nil}, nil
}
