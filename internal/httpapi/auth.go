package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/oppositenum/maolaile/internal/store"
)

const cookieName = "maolaile_session"
const sessionLife = 12 * time.Hour

type session struct {
	owner   string
	space   *workspace
	expires time.Time
}
type sessionStore struct {
	mu      sync.Mutex
	entries map[string]session
}

func (s *sessionStore) clean(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for key, item := range s.entries {
				if !item.expires.After(now) {
					delete(s.entries, key)
				}
			}
			s.mu.Unlock()
		}
	}
}

func sessionKey(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *sessionStore) lookup(r *http.Request) (session, bool) {
	key := sessionKey(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.entries[key]
	if !ok || !item.expires.After(time.Now()) {
		delete(s.entries, key)
		return session{}, false
	}
	return item, true
}

func (s *sessionStore) rotate(w http.ResponseWriter, r *http.Request, item session) {
	c := &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: -1}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, sessionKey(r))
	if item.space != nil {
		if s.entries == nil {
			s.entries = make(map[string]session)
		}
		c.Value = rand.Text() + rand.Text()
		item.expires = time.Now().Add(sessionLife)
		s.entries[c.Value] = item
		c.MaxAge = int(sessionLife.Seconds())
	}
	http.SetCookie(w, c)
}

type loginBody struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

func credentials(w http.ResponseWriter, r *http.Request) (loginBody, bool) {
	var body loginBody
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if media != "application/json" || dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(body.Account) == "" || body.Password == "" {
		writeError(w, 400, "请填写账号和密码")
		return loginBody{}, false
	}
	body.Account = strings.TrimSpace(body.Account)
	return body, true
}

func (item session) describe(w http.ResponseWriter) {
	rt, ok := item.space.dir.Get(item.owner)
	if !ok {
		writeError(w, 401, "请重新登录")
		return
	}
	snap := rt.Snapshot()
	writeJSON(w, 200, map[string]any{"owner": map[string]string{"id": snap.ID, "name": snap.Name}})
}

func (p *Portal) login(w http.ResponseWriter, r *http.Request) {
	body, ok := credentials(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	logged, err := p.client.Login(ctx, body.Account, body.Password)
	if err != nil {
		writeError(w, 401, "登录未成功，请检查游戏账号、密码及网络")
		return
	}
	space, err := p.open(ctx, logged.UID, &logged, body.Password)
	if errors.Is(err, store.ErrOwnership) {
		writeError(w, 409, "这个游戏账号已绑定为子账号，请使用所属主账号登录")
		return
	}
	if err != nil {
		writeError(w, 502, "进入游戏或加载账号失败，请检查服务状态")
		return
	}
	item := session{owner: logged.UID, space: space}
	p.sessions.rotate(w, r, item)
	item.describe(w)
}

func (p *Portal) authorized(w http.ResponseWriter, r *http.Request) {
	item, ok := p.sessions.lookup(r)
	if !ok {
		writeError(w, 401, "请登录主账号")
		return
	}
	if r.URL.Path == "/api/session" && r.Method == "GET" {
		item.describe(w)
		return
	}
	expected := r.Header.Get("X-Owner-ID")
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/accounts/") && strings.HasSuffix(r.URL.Path, "/play") {
		expected = r.URL.Query().Get("owner")
	}
	if expected != item.owner {
		writeError(w, 401, "登录账号已切换，请刷新后重试")
		return
	}
	if (r.URL.Path == "/api/logout" || r.URL.Path == "/usr/logout") && r.Method == "POST" {
		p.sessions.rotate(w, r, session{})
		writeJSON(w, 200, map[string]string{"status": "logged-out"})
		return
	}
	item.space.routes.ServeHTTP(w, r)
}

func (p *Portal) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, asset := range []string{"console.css", "console.js"} {
		mux.HandleFunc("GET /"+asset, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "web/"+asset) })
	}
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("POST /api/login", p.login)
	mux.HandleFunc("POST /pub/login", p.login)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && (r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".html")) {
			http.ServeFile(w, r, "web/index.html")
			return
		}
		p.authorized(w, r)
	})
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			writeError(w, 403, "禁止跨站操作")
			return
		}
		if r.Method == http.MethodHead && r.URL.Path != "/api/health" {
			writeError(w, 405, "不支持该请求")
			return
		}
		mux.ServeHTTP(w, r)
	}))
}
