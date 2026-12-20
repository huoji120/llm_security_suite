package desk

import (
	"crypto/sha256"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebConfigRequired(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	if _, err := LoadWebAuth(path); err == nil {
		t.Fatal("missing config opened the desk")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("server created credentials")
	}
	for _, data := range []string{
		"port: 0\nusername: admin\npassword: test",
		"port: 65536\nusername: admin\npassword: test",
		"port: 7420\nusername: admin\npassword: ''",
		"port: 7420\npassword: test",
		"port: 7420\nusername: admin\npassword_sha256: test",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadWebAuth(path); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}

func TestWebLoginAndSessionBoundaries(t *testing.T) {
	dir := t.TempDir()
	const password = "测试 #" + " pass "
	config := "port: 17321\nusername: tester\npassword: '" + password + "'\n"
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	auth, err := LoadWebAuth(path)
	if err != nil || auth.Port != "17321" {
		t.Fatal("configuration not loaded", err)
	}
	app := workspace(t, dir)
	defer app.Close()
	handler := app.Handler(os.DirFS(t.TempDir()), auth)
	var cookie *http.Cookie
	call := func(path string, body row, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:17321"+path, strings.NewReader(encode(body)))
		req.RemoteAddr = "127.0.0.1:4555"
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d", path, w.Code, want)
		}
		return w
	}
	const login = "/api/auth/login"
	challengeBody := func() row {
		t.Helper()
		w := call("/api/auth/captcha", nil, 200)
		id := w.Header().Get("X-Captcha-ID")
		if _, err := png.Decode(w.Body); err != nil || len(auth.challenges[id].code) != 4 {
			t.Fatal("invalid PNG or challenge", err)
		}
		return row{"id": id, "code": auth.challenges[id].code, "username": "tester", "password_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(password)))}
	}
	call("/api/clients", nil, 401)
	call("/api/guardian", nil, 401)
	call("/api/shutdown", row{}, 401)
	call("/worker", nil, 200)
	call("/worker", row{}, 401)
	if w := call("/api/ci/1", row{}, 401); !strings.Contains(w.Body.String(), "项目令牌") {
		t.Fatal("CI did not use its own authorization")
	}
	bad := challengeBody()
	bad["password"] = password
	call(login, bad, 400)
	bad = challengeBody()
	bad["code"] = "wrong"
	call(login, bad, 400)
	bad = challengeBody()
	bad["password_sha256"] = password
	call(login, bad, 401)
	bad = challengeBody()
	bad["username"] = "other"
	call(login, bad, 401)
	bad = challengeBody()
	auth.challenges[bad["id"].(string)] = challenge{bad["code"].(string), time.Now().Add(-time.Second)}
	call(login, bad, 400)
	good := challengeBody()
	cookies := call(login, good, 200).Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/api/" {
		t.Fatal("missing protected session cookie")
	}
	call(login, good, 400)
	cookie = cookies[0]
	call("/api/clients", nil, 200)
	call("/api/auth/logout", row{}, 200)
	call("/api/clients", nil, 401)
	cookie = call(login, challengeBody(), 200).Result().Cookies()[0]
	auth.sessions[cookie.Value] = time.Now().Add(-time.Second)
	call("/api/state", nil, 401)
	if saved, err := os.ReadFile(path); err != nil || string(saved) != config {
		t.Fatal("login changed server configuration")
	}
}
