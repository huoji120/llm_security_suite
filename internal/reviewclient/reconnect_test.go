package reviewclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	wire "code-review-agent/internal/reviewwire"
)

type loopTransport func(*http.Request) (*http.Response, error)

func (f loopTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestReconnectAfterTemporaryFailures(t *testing.T) {
	for _, heartbeat := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c, err := New(Config{Server: "http://127.0.0.1:7420", Name: "node", Password: "fixture-only"}, "")
			if err != nil {
				t.Fatal(err)
			}
			c.key = wire.Key("fixture-only", make([]byte, 32))
			var attempts []time.Duration
			start := time.Now()
			c.http.Transport = loopTransport(func(req *http.Request) (*http.Response, error) {
				buf, _ := io.ReadAll(req.Body)
				s, nonce, err := wire.Open(c.key, buf)
				if err != nil {
					t.Fatal(err)
				}
				if s.Event != "next" && !heartbeat || s.Event != "heartbeat" && heartbeat {
					t.Fatal("unexpected request", s.Event)
				}
				attempts = append(attempts, time.Since(start))
				status := http.StatusOK
				h := http.Header{}
				switch len(attempts) {
				case 1:
					return nil, io.ErrUnexpectedEOF
				case 2:
					status = 503
				case 3:
					status = 401
				case 4:
				case 5:
					status = 401
					h.Set("X-Review-Auth", "rejected")
				default:
					t.Fatal("continued after credential revocation")
				}
				b, err := wire.SealReply(c.key, nonce, wire.Assignment{})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(b))}, nil
			})
			if heartbeat {
				err = c.heartbeat(context.Background(), 1)
			} else {
				err = c.Run(context.Background())
			}
			if !errors.Is(err, ErrRevoked) || len(attempts) != 5 {
				t.Fatal(err, attempts)
			}
			interval := 5 * time.Second
			if heartbeat {
				interval = 6 * time.Second
			}
			if attempts[3]-attempts[0] != 7*time.Second || attempts[4]-attempts[3] != interval {
				t.Fatal("retry did not back off/reset", attempts)
			}
		})
	}
}
