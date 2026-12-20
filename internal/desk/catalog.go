package desk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"code-review-agent/internal/config"
)

// Catalog APIs are not generation endpoints. Only forward the user's key to
// the selected base URL, never to a redirect or a provider-supplied link.
var catalogHTTP = &http.Client{
	Timeout:       8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func modelBase(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", invalid("请输入不含凭据、查询参数的 HTTP(S) API 地址")
	}
	base := strings.TrimRight(u.String(), "/")
	if base == "https://api.openai.com" {
		return base + "/v1", nil
	}
	for _, suffix := range []string{"/responses", "/chat/completions", "/models"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimRight(strings.TrimSuffix(base, suffix), "/"), nil
		}
	}
	return base, nil
}

type parameters struct {
	Output      *int     `json:"max_output_tokens,omitempty"`
	Context     *int     `json:"max_context_tokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
}
type catalogModel struct {
	ID string `json:"id"`
	parameters
	Effort       string `json:"effort,omitempty"`
	Continuation *bool  `json:"continuation,omitempty"`
	Compaction   *bool  `json:"compaction,omitempty"`
}

const maxOutput = 1 << 20
const maxContext = 1 << 30

func (p *parameters) defaults(model, endpoint string) error {
	output, temp, topP := config.DefaultOutputTokens, config.DefaultTemperature, 1.0
	if p.Context == nil || *p.Context == 0 {
		window := config.ContextWindow(model, endpoint)
		p.Context = &window
	}
	if p.Output == nil {
		if *p.Context > 0 {
			output = min(output, *p.Context)
		}
		p.Output = &output
	}
	if p.Temperature == nil {
		p.Temperature = &temp
	}
	if p.TopP == nil {
		p.TopP = &topP
	}
	if *p.Output < 1 || *p.Output > maxOutput || *p.Context < 0 || *p.Context > maxContext || (*p.Context > 0 && *p.Output > *p.Context) {
		return invalid("请检查最大输出和上下文窗口，输出不能大于上下文")
	}
	if *p.Temperature < 0 || *p.Temperature > 2 || *p.TopP <= 0 || *p.TopP > 1 {
		return invalid("Temperature 范围为 0–2，Top P 必须大于 0 且不超过 1")
	}
	return nil
}

func numeric(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, e := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, e == nil
	}
	return 0, false
}
func modelInfo(v any) catalogModel {
	if id, ok := v.(string); ok {
		return catalogModel{ID: strings.TrimSpace(id)}
	}
	m, _ := v.(row)
	id, _ := m["id"].(string)
	if id == "" {
		id, _ = m["model"].(string)
	}
	info := catalogModel{ID: strings.TrimSpace(id)}
	sources := []row{m}
	for _, k := range []string{"top_provider", "limits", "capabilities", "metadata", "model_info", "default_parameters", "defaults", "generation_config"} {
		if nested, ok := m[k].(row); ok {
			sources = append(sources, nested)
		}
	}
	tokens := func(limit int, keys ...string) *int {
		for _, k := range keys {
			for _, src := range sources {
				if n, ok := numeric(src[k]); ok && n > 0 && n <= float64(limit) && float64(int(n)) == n {
					x := int(n)
					return &x
				}
			}
		}
		return nil
	}
	// A context window or an input-only limit is NOT an output allowance.
	info.Output = tokens(maxOutput, "max_output_tokens", "max_completion_tokens", "max_new_tokens", "maxOutputTokens", "output_token_limit", "max_tokens")
	info.Context = tokens(maxContext, "context_window", "context_length", "max_context_tokens", "max_context_length", "max_model_len", "max_position_embeddings", "contextLength", "contextWindow")
	if info.Output != nil && info.Context != nil && *info.Output > *info.Context {
		info.Output = nil
	}
	for _, src := range sources {
		if n, ok := numeric(src["temperature"]); info.Temperature == nil && ok && n >= 0 && n <= 2 {
			info.Temperature = &n
		}
		if n, ok := numeric(src["top_p"]); info.TopP == nil && ok && n > 0 && n <= 1 {
			info.TopP = &n
		}
		if info.Effort == "" {
			effort, _ := src["reasoning_effort"].(string)
			info.Effort = config.NormalizeEffort(effort)
		}
		if supported, ok := src["supports_previous_response_id"].(bool); ok && info.Continuation == nil {
			info.Continuation = &supported
		}
		for _, key := range []string{"supports_server_side_compaction", "supports_context_management", "server_side_compaction"} {
			if supported, ok := src[key].(bool); ok && info.Compaction == nil {
				info.Compaction = &supported
			}
		}
		if params, ok := src["supported_parameters"].([]any); ok && info.Compaction == nil {
			for _, p := range params {
				if p == "context_management" {
					supported := true
					info.Compaction = &supported
				}
			}
		}
	}
	return info
}
func readCatalog(ctx context.Context, base, key, model string) ([]catalogModel, error) {
	endpoint := base + "/models"
	if model != "" {
		if !text(model, 256) || model == "." || model == ".." {
			return nil, invalid("模型 ID 无效")
		}
		endpoint += "/" + url.PathEscape(model)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, invalid("模型地址无效")
	}
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := catalogHTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, invalid("读取模型信息超时")
		}
		return nil, invalid("无法访问模型服务，请检查地址、网络和证书")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 401, 403:
		return nil, invalid("模型服务拒绝访问，请检查 API Key 和模型读取权限")
	case 404, 405, 501:
		return nil, invalid("服务未提供该模型查询接口")
	case 429:
		return nil, invalid("模型服务限流，请稍后重试")
	default:
		return nil, invalid("模型查询失败，HTTP " + strconv.Itoa(res.StatusCode))
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit {
		return nil, invalid("模型信息读取失败或超过 4 MiB")
	}
	var data any
	if json.Unmarshal(b, &data) != nil {
		return nil, invalid("模型接口未返回有效 JSON")
	}
	if obj, ok := data.(row); ok {
		if val, ok := obj["data"]; ok {
			data = val
		} else if list, ok := obj["models"]; ok {
			data = list
		}
	}
	if model != "" {
		// Some relays route /models/:id through the list handler.
		if list, ok := data.([]any); ok {
			for _, v := range list {
				entry := modelInfo(v)
				if entry.ID == model {
					return []catalogModel{entry}, nil
				}
			}
		}
		entry := modelInfo(data)
		if entry.ID != model {
			return nil, invalid("模型详情缺少对应 ID 或与所选模型不符")
		}
		return []catalogModel{entry}, nil
	}
	list, ok := data.([]any)
	if !ok {
		return nil, invalid("服务未返回兼容的模型列表")
	}
	seen := map[string]bool{}
	items := make([]catalogModel, 0, min(len(list), 256))
	for _, v := range list {
		entry := modelInfo(v)
		if !text(entry.ID, 256) || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		items = append(items, entry)
	}
	if len(items) == 0 {
		return nil, invalid("此连接没有可用的模型 ID")
	}
	return items, nil
}
func (a *App) discover(r *http.Request) (any, error) {
	var v struct {
		Endpoint, Key, Model string
		SavedID              int64 `json:"saved_id"`
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	if v.SavedID > 0 {
		// A stored credential can only be used with its own stored provider.
		var env string
		if err := a.db.QueryRow(`SELECT endpoint,api_key,key_env FROM models WHERE id=?`, v.SavedID).Scan(&v.Endpoint, &v.Key, &env); err != nil {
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
	if len(v.Key) > 4096 || strings.ContainsAny(v.Key, "\r\n") {
		return nil, invalid("API Key 格式无效")
	}
	models, err := readCatalog(r.Context(), base, strings.TrimSpace(v.Key), v.Model)
	if err != nil {
		return nil, err
	}
	return row{"models": models, "endpoint": base}, nil
}
func (a *App) saveParameters(r *http.Request) (any, error) {
	var v struct {
		parameters
		Effort               string
		Stream, Continuation bool
	}
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	var model, endpoint string
	if v.Context == nil || *v.Context == 0 {
		if err := a.db.QueryRow(`SELECT model,endpoint FROM models WHERE id=?`, id(r)).Scan(&model, &endpoint); err != nil {
			return nil, err
		}
	}
	if err := v.defaults(model, endpoint); err != nil {
		return nil, err
	}
	v.Effort = config.NormalizeEffort(v.Effort)
	if v.Effort == "" {
		return nil, invalid("推理强度无效")
	}
	return true, changed(a.db.Exec(`UPDATE models SET max_output_tokens=?,max_context_tokens=?,temperature=?,top_p=?,effort=?,stream=?,continuation=(protocol='responses' AND ?) WHERE id=?`, *v.Output, *v.Context, *v.Temperature, *v.TopP, v.Effort, v.Stream, v.Continuation, id(r)))
}
