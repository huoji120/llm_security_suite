package desk

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"time"
)

const sessionLifetime = 12 * time.Hour

type challenge struct {
	code    string
	expires time.Time
}

type WebAuth struct {
	Port     string
	username string
	digest   [sha256.Size]byte

	mu         sync.Mutex
	challenges map[string]challenge
	sessions   map[string]time.Time
	failures   int
	reset      time.Time
}

func (a *WebAuth) cookieName() string { return "review_desk_" + a.Port }

func (a *WebAuth) authenticated(r *http.Request) bool {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.sessions[c.Value])
}

func authError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(row{"error": message})
}

func (a *WebAuth) routes(mux *http.ServeMux) {
	register := func(pattern string, handle http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if !localDeskRequest(r) {
				authError(w, http.StatusForbidden, "工作台仅允许本机同源访问")
				return
			}
			handle(w, r)
		})
	}
	register("GET /api/auth/session", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(row{"authenticated": a.authenticated(r)})
	})
	register("GET /api/auth/captcha", a.captcha)
	register("POST /api/auth/login", a.login)
	register("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		a.setSession(w, r, "")
		_ = json.NewEncoder(w).Encode(true)
	})
}

func (a *WebAuth) captcha(w http.ResponseWriter, r *http.Request) {
	id, code := token(), captchaCode()
	now := time.Now()
	a.mu.Lock()
	maps.DeleteFunc(a.challenges, func(_ string, c challenge) bool { return !now.Before(c.expires) })
	if len(a.challenges) >= 128 {
		a.mu.Unlock()
		authError(w, http.StatusTooManyRequests, "验证码请求过多，请稍后刷新")
		return
	}
	a.challenges[id] = challenge{code, now.Add(2 * time.Minute)}
	a.mu.Unlock()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Captcha-ID", id)
	writeCaptcha(w, code)
}

func (a *WebAuth) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username       string `json:"username"`
		PasswordSHA256 string `json:"password_sha256"`
		ID             string `json:"id"`
		Code           string `json:"code"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if decode(r, &input) != nil {
		authError(w, http.StatusBadRequest, "登录信息格式错误")
		return
	}
	status, message := a.verify(input.Username, input.PasswordSHA256, input.ID, input.Code)
	if status != http.StatusOK {
		authError(w, status, message)
		return
	}
	a.setSession(w, r, token())
	_ = json.NewEncoder(w).Encode(true)
}

func (a *WebAuth) verify(username, digest, id, code string) (int, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	c, found := a.challenges[id]
	delete(a.challenges, id)
	if !now.Before(a.reset) {
		a.failures, a.reset = 0, now.Add(time.Minute)
	}
	if a.failures >= 8 {
		return http.StatusTooManyRequests, "登录失败次数过多，请一分钟后再试"
	}
	if !found || !now.Before(c.expires) || code != c.code {
		a.failures++
		return http.StatusBadRequest, "验证码错误或已过期，请重新输入"
	}
	sum, err := hex.DecodeString(digest)
	if err != nil || subtle.ConstantTimeCompare(sum, a.digest[:]) != 1 || username != a.username {
		a.failures++
		return http.StatusUnauthorized, "用户名或密码错误"
	}
	a.failures = 0
	return http.StatusOK, ""
}

func (a *WebAuth) setSession(w http.ResponseWriter, r *http.Request, id string) {
	cookie := &http.Cookie{Name: a.cookieName(), Path: "/api/", Value: id, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: -1}
	a.mu.Lock()
	if old, err := r.Cookie(cookie.Name); err == nil {
		delete(a.sessions, old.Value)
	}
	if id != "" {
		now := time.Now()
		maps.DeleteFunc(a.sessions, func(_ string, expires time.Time) bool { return !now.Before(expires) })
		a.sessions[id] = now.Add(sessionLifetime)
		cookie.MaxAge = int(sessionLifetime.Seconds())
	}
	a.mu.Unlock()
	http.SetCookie(w, cookie)
}
