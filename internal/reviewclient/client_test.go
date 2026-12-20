package reviewclient

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func TestRemoteDirectoryScope(t *testing.T) {
	root := t.TempDir()
	c, err := New(Config{Server: "https://review.example.test", Password: "fixture-only", Name: "node", Projects: []Project{{Source: wire.Source{Type: "local", Name: "workspace"}, Path: root}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if c.directoryStatus(root) != "ok" || c.directoryStatus(t.TempDir()) != "outside" {
		t.Fatal("remote workspace boundary")
	}
}
func TestWorkerTransports(t *testing.T) {
	salt := bytes.Repeat([]byte{1}, 32)
	password := "fixture-only"
	key := wire.Key(password, salt)
	for _, tls := range []bool{false, true} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				w.Write(salt)
				return
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil || bytes.Contains(raw, []byte(password)) || bytes.Contains(raw, []byte("node-test")) || r.Header.Get("X-Review-Client") != wire.Tag(key) {
				t.Error("invalid envelope")
			}
			body, nonce, err := wire.Open(key, raw)
			if err != nil || body.Name != "node-test" || len(body.Catalog) != 0 {
				t.Error("bad request", err)
			}
			b, err := wire.SealReply(key, nonce, wire.Assignment{Kind: "private-assignment"})
			if err != nil || bytes.Contains(b, []byte("private-assignment")) {
				t.Error("unencrypted reply")
			}
			other, err := wire.Seal(key, wire.Submission{Event: "next"})
			if err != nil {
				t.Error(err)
			}
			if _, err = wire.OpenReply(key, other, b); err == nil {
				t.Error("accepted unrelated reply")
			}
			w.Write(b)
		})
		s := httptest.NewUnstartedServer(handler)
		if tls {
			s.StartTLS()
		} else {
			s.Start()
		}
		c, err := New(Config{Server: s.URL, Name: "node-test", Password: password}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		c.http.Transport = s.Client().Transport
		if err = c.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	if _, err := New(Config{Server: "http://192.0.2.1:7443", Password: password, Name: "node"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}
