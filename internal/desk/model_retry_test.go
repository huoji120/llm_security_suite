package desk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"code-review-agent/internal/llm"
)

func TestModelRetryExhaustionAndReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		for turn := 1; turn <= 3; turn++ {
			var notices []string
			start := time.Now()
			resp, err := retryModel(t.Context(), func() (llm.ToolResponse, error) {
				attempts++
				if attempts%11 == 0 && turn < 3 {
					return llm.ToolResponse{ResponseID: fmt.Sprint(turn)}, nil
				}
				return llm.ToolResponse{Calls: []llm.FunctionCall{{Name: "partial"}}}, fmt.Errorf("模型未完成: %w", context.DeadlineExceeded)
			}, func(text string) { notices = append(notices, text) })
			if len(notices) != 10 || attempts != turn*11 || !strings.Contains(notices[0], "1/10") || !strings.Contains(notices[9], "10/10") || time.Since(start) != 105*time.Second {
				t.Fatal(attempts, notices, time.Since(start))
			}
			if len(resp.Calls) != 0 {
				t.Fatal("failed tool escaped")
			}
			if turn < 3 {
				if err != nil || resp.ResponseID != fmt.Sprint(turn) {
					t.Fatal(resp, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "已连续重试 10 次") {
				t.Fatal(err)
			}
		}
	})
}
func TestModelRetryPolicyAndCancellation(t *testing.T) {
	for _, err := range []error{io.ErrUnexpectedEOF, io.EOF, &url.Error{Op: "Post", URL: "https://example.invalid", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}, fmt.Errorf("%w: %w", llm.ErrIncompleteGeneration, context.DeadlineExceeded), errors.New("openai status 408: timeout"), errors.New("openai status 429: rate limited"), errors.New("openai status 503: overloaded"), errors.New("openai status 504: gateway timeout")} {
		if transientModelFailure(err) == "" {
			t.Errorf("missed transient error %v", err)
		}
	}
	for _, err := range []error{context.Canceled, llm.ErrToolProtocol, llm.ErrContextOverflow, llm.ErrContinuationRejected, llm.ErrIncompleteGeneration, errors.New("openai status 503: insufficient_quota"), errors.New("openai status 429: 余额不足"), errors.New("openai status 401: unauthorized"), errors.New("openai status 400: invalid input")} {
		if transientModelFailure(err) != "" {
			t.Errorf("retry unsafe: %v", err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		n := 0
		_, err := retryModel(ctx, func() (llm.ToolResponse, error) { n++; return llm.ToolResponse{}, io.ErrUnexpectedEOF }, func(string) { time.AfterFunc(100*time.Millisecond, func() { cancel(errBudget) }) })
		if n != 1 || !errors.Is(err, errBudget) {
			t.Fatal(n, err)
		}
	})
}
