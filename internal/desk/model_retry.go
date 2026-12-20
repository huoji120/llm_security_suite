package desk

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	"code-review-agent/internal/llm"
)

const modelRetryLimit = 10

// Retry only the uncommitted model exchange. A successful generation returns
// immediately, so the next request (including another member's) starts at zero.
func retryModel(ctx context.Context, request func() (llm.ToolResponse, error), notice func(string)) (llm.ToolResponse, error) {
	delay := time.Second
	for retry := 0; ; retry++ {
		if ctx.Err() != nil {
			return llm.ToolResponse{}, context.Cause(ctx)
		}
		result, err := request()
		if ctx.Err() != nil {
			return llm.ToolResponse{}, context.Cause(ctx)
		}
		if err == nil {
			return result, nil
		}
		reason := transientModelFailure(err)
		if reason == "" {
			return llm.ToolResponse{}, err
		}
		if retry == modelRetryLimit {
			return llm.ToolResponse{}, invalid(fmt.Sprintf("%s，已连续重试 %d 次仍未恢复", reason, retry))
		}
		notice(fmt.Sprintf("%s，%d 秒后重试 %d/%d", reason, int(delay/time.Second), retry+1, modelRetryLimit))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return llm.ToolResponse{}, context.Cause(ctx)
		case <-timer.C:
		}
		delay = min(15*time.Second, delay*2)
	}
}

func transientModelFailure(err error) string {
	if err == nil || errors.Is(err, context.Canceled) {
		return ""
	}
	if errors.Is(err, llm.ErrResponsesInterrupted) {
		var protocol *llm.ToolProtocolError
		if errors.As(err, &protocol) {
			return "Responses 流中断：" + protocolReason(protocol, nil)
		}
		return "Responses 流中断，缺少完整结束事件"
	}
	if errors.Is(err, llm.ErrToolProtocol) || overflow(err) {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "模型响应超时"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "模型连接提前关闭"
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return ""
	}
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		err = requestErr.Err
	}
	var network net.Error
	if errors.As(err, &network) {
		if network.Timeout() {
			return "模型响应超时"
		}
		return "模型网络连接失败"
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"insufficient", "quota", "balance", "billing", "payment required", "credits exhausted", "余额", "额度不足", "欠费"} {
		if strings.Contains(msg, marker) {
			return ""
		}
	}
	switch {
	case strings.Contains(msg, "stream_interrupted"), strings.Contains(msg, "stream interrupted"), strings.Contains(msg, "stream closed"), strings.Contains(msg, "stream disconnected"), strings.Contains(msg, "stream ended before"), strings.Contains(msg, "stream prematurely"), strings.Contains(msg, "upstream stream"), strings.Contains(msg, "unexpected eof"), strings.Contains(msg, "connection closed"), strings.Contains(msg, "response.cancelled"):
		return "Responses 流中断"
	case strings.HasPrefix(msg, "openai status 408:"), strings.HasPrefix(msg, "openai status 504:"):
		return "模型响应超时"
	case strings.HasPrefix(msg, "openai status 429:"), strings.Contains(msg, "rate_limit_exceeded"):
		return "模型请求限流"
	case strings.HasPrefix(msg, "openai status 5"), strings.Contains(msg, "server_error"), strings.Contains(msg, "service_unavailable"), strings.Contains(msg, "overloaded_error"):
		return "模型服务暂不可用"
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "connection refused"), strings.Contains(msg, "broken pipe"), strings.Contains(msg, "stream error: stream id"):
		return "模型连接中断"
	}
	return ""
}
