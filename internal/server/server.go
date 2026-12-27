// Package server is Routine's HTTP side: the JSON API, sign-in, the watch
// API and the web app's static files.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/config"
	"github.com/tborwi/routine/internal/sched"
	"github.com/tborwi/routine/internal/store"
)

const (
	sessionCookie = "routine_session"
	flowCookie    = "routine_flow"
	sessionTTL    = 180 * 24 * time.Hour
	maxBlocks     = 500
	maxPushSubs   = 20
	maxChannels   = 20
	maxDevices    = 20
)

// Options wires the server to the rest of Routine.
type Options struct {
	Config      *config.Config
	Store       *store.Store
	Auth        *auth.Registry
	Deliver     sched.Deliverer
	VAPIDPublic string
	Version     string
	Log         *slog.Logger
	Static      fs.FS
	Now         func() time.Time
}

// Server handles every request.
type Server struct {
	Options
	mux       *http.ServeMux
	files     map[string]staticFile
	authLimit *limiter
	pairLimit *limiter
	pollLimit *limiter
	testLimit *limiter
}

// New builds the server and its routes.
func New(o Options) (*Server, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Server{
		Options:   o,
		mux:       http.NewServeMux(),
		authLimit: newLimiter(20, 5*time.Minute),
		pairLimit: newLimiter(20, 10*time.Minute),
		pollLimit: newLimiter(240, time.Minute),
		testLimit: newLimiter(30, 10*time.Minute),
	}
	if err := s.loadStatic(); err != nil {
		return nil, err
	}
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	m.HandleFunc("GET /api/config", s.handleConfig)

	m.HandleFunc("POST /api/auth/signup", s.handleSignup)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.HandleFunc("GET /auth/{provider}", s.handleOAuthStart)
	m.HandleFunc("GET /auth/{provider}/callback", s.handleOAuthCallback)
	m.HandleFunc("POST /auth/{provider}/callback", s.handleOAuthCallback)

	m.Handle("GET /api/me", s.user(s.handleMe))
	m.Handle("PATCH /api/me", s.user(s.handleUpdateMe))
	m.Handle("DELETE /api/me", s.user(s.handleDeleteMe))
	m.Handle("PUT /api/me/password", s.user(s.handleSetPassword))
	m.Handle("DELETE /api/me/identities/{provider}/{subject}", s.user(s.handleUnlink))

	m.Handle("GET /api/blocks", s.user(s.handleListBlocks))
	m.Handle("POST /api/blocks", s.user(s.handleCreateBlock))
	m.Handle("PATCH /api/blocks/{id}", s.user(s.handleUpdateBlock))
	m.Handle("DELETE /api/blocks/{id}", s.user(s.handleDeleteBlock))
	m.Handle("GET /api/export", s.user(s.handleExport))
	m.Handle("POST /api/import", s.user(s.handleImport))

	m.Handle("GET /api/delivery", s.user(s.handleDelivery))
	m.Handle("POST /api/push", s.user(s.handleAddPush))
	m.Handle("DELETE /api/push/{id}", s.user(s.handleDeletePush))
	m.Handle("POST /api/channels", s.user(s.handleAddChannel))
	m.Handle("PATCH /api/channels/{id}", s.user(s.handleUpdateChannel))
	m.Handle("DELETE /api/channels/{id}", s.user(s.handleDeleteChannel))
	m.Handle("POST /api/test", s.user(s.handleTest))
	m.Handle("POST /api/pair/approve", s.user(s.handleApprovePair))
	m.Handle("DELETE /api/devices/{id}", s.user(s.handleDeleteDevice))

	m.HandleFunc("POST /api/pair/start", s.handleStartPair)
	m.HandleFunc("POST /api/pair/poll", s.handlePollPair)
	m.Handle("GET /api/watch/schedule", s.device(s.handleWatchSchedule))
	m.Handle("DELETE /api/watch/device", s.device(s.handleWatchUnpair))

	m.HandleFunc("GET /", s.handleStatic)
	return s, nil
}

// ServeHTTP adds security headers and cross-site request checks.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; "+
		"connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if s.Config.Secure() {
		h.Set("Strict-Transport-Security", "max-age=15552000")
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !s.sameOrigin(r) {
			writeErr(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		if r.Method == http.MethodPost && !isJSON(r) {
			writeErr(w, http.StatusUnsupportedMediaType, "send JSON (Content-Type: application/json)")
			return
		}
	}
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.Log.Error("panic", "path", r.URL.Path, "err", v)
			writeErr(w, http.StatusInternalServerError, "internal error")
		}
	}()
	s.mux.ServeHTTP(w, r)
}

// sameOrigin refuses requests a browser marks as coming from another site.
// Clients that send neither header (watch apps, curl) pass.
func (s *Server) sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return false
	case "same-origin", "none":
		return true
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil {
			return false
		}
		return u.Host == r.Host || u.Host == s.Config.BaseURL.Host
	}
	return true
}

func isJSON(r *http.Request) bool {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mt == "application/json"
}

// ---------------------------------------------------------------- helpers

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, apiError{Error: msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "bad JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.Log.Error("request failed", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

// clientIP is the address used for rate limits.
func (s *Server) clientIP(r *http.Request) string {
	if s.Config.TrustProxy {
		for _, h := range []string{"CF-Connecting-IP", "X-Real-IP"} {
			if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
				return v
			}
		}
		if v := r.Header.Get("X-Forwarded-For"); v != "" {
			return strings.TrimSpace(strings.Split(v, ",")[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) cookie(name, value string, maxAge int, sameSite http.SameSite, p string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: p, MaxAge: maxAge, HttpOnly: true,
		Secure: s.Config.Secure(), SameSite: sameSite}
}

// ---------------------------------------------------------------- sessions

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	tok := auth.NewToken()
	now := s.Now()
	if err := s.Store.CreateSession(r.Context(), auth.HashToken(tok), userID, now.Unix(), now.Add(sessionTTL).Unix()); err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(sessionCookie, tok, int(sessionTTL.Seconds()), http.SameSiteLaxMode, "/"))
	return nil
}

func (s *Server) currentUser(r *http.Request) (*store.User, []byte) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	hash := auth.HashToken(c.Value)
	u, _, err := s.Store.SessionUser(r.Context(), hash, s.Now().Unix())
	if err != nil {
		return nil, nil
	}
	return u, hash
}

type userHandler func(w http.ResponseWriter, r *http.Request, u *store.User)

// user requires a signed-in user. Sessions slide: one used within its last
// 150 days is renewed for another 180.
func (s *Server) user(h userHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeErr(w, http.StatusUnauthorized, "sign in first")
			return
		}
		hash := auth.HashToken(c.Value)
		now := s.Now()
		u, exp, err := s.Store.SessionUser(r.Context(), hash, now.Unix())
		if errors.Is(err, store.ErrNotFound) {
			http.SetCookie(w, s.cookie(sessionCookie, "", -1, http.SameSiteLaxMode, "/"))
			writeErr(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if err != nil {
			s.internal(w, err)
			return
		}
		if time.Unix(exp, 0).Sub(now) < 150*24*time.Hour {
			if err := s.Store.ExtendSession(r.Context(), hash, now.Add(sessionTTL).Unix()); err == nil {
				http.SetCookie(w, s.cookie(sessionCookie, c.Value, int(sessionTTL.Seconds()), http.SameSiteLaxMode, "/"))
			}
		}
		h(w, r, u)
	})
}

type deviceHandler func(w http.ResponseWriter, r *http.Request, d *store.Device, u *store.User)

// device requires a paired watch's bearer token.
func (s *Server) device(h deviceHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			writeErr(w, http.StatusUnauthorized, "missing device token")
			return
		}
		d, err := s.Store.DeviceByToken(r.Context(), auth.HashToken(strings.TrimSpace(tok)))
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusUnauthorized, "unknown device: pair it again")
			return
		}
		if err != nil {
			s.internal(w, err)
			return
		}
		u, err := s.Store.GetUser(r.Context(), d.UserID)
		if err != nil {
			s.internal(w, err)
			return
		}
		now := s.Now().Unix()
		if now-d.LastSeenAt > 60 {
			_ = s.Store.TouchDevice(r.Context(), d.ID, now)
			d.LastSeenAt = now
		}
		h(w, r, d, u)
	})
}

// ---------------------------------------------------------------- rate limits

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
	sweep  time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

// allow records a hit for key and reports whether it is within the limit.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cut := now.Add(-l.window)
	if now.Sub(l.sweep) > l.window {
		for k, v := range l.hits {
			if len(v) == 0 || v[len(v)-1].Before(cut) {
				delete(l.hits, k)
			}
		}
		l.sweep = now
	}
	v := l.hits[key]
	i := 0
	for i < len(v) && v[i].Before(cut) {
		i++
	}
	v = v[i:]
	if len(v) >= l.max {
		l.hits[key] = v
		return false
	}
	l.hits[key] = append(v, now)
	return true
}

// ---------------------------------------------------------------- static files

type staticFile struct {
	body  []byte
	ctype string
	etag  string
	cache string
}

func (s *Server) loadStatic() error {
	s.files = map[string]staticFile{}
	return fs.WalkDir(s.Static, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, ".go") {
			return err
		}
		b, err := fs.ReadFile(s.Static, p)
		if err != nil {
			return err
		}
		ext := path.Ext(p)
		ctype := mime.TypeByExtension(ext)
		switch ext {
		case ".webmanifest":
			ctype = "application/manifest+json"
		case ".js":
			ctype = "text/javascript; charset=utf-8"
		case ".svg":
			ctype = "image/svg+xml"
		}
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		sum := sha256.Sum256(b)
		cache := "no-cache" // revalidate: updates show at once, ETags keep it cheap
		if strings.HasPrefix(p, "icons/") {
			cache = "public, max-age=604800"
		}
		s.files["/"+p] = staticFile{body: b, ctype: ctype, etag: `"` + hex.EncodeToString(sum[:8]) + `"`, cache: cache}
		return nil
	})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/" {
		p = "/index.html"
	}
	f, ok := s.files[p]
	if !ok || strings.HasPrefix(p, "/api/") {
		if strings.HasPrefix(p, "/api/") {
			writeErr(w, http.StatusNotFound, "no such API")
			return
		}
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("Cache-Control", f.cache)
	h.Set("ETag", f.etag)
	if p == "/sw.js" {
		h.Set("Service-Worker-Allowed", "/")
	}
	if r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(f.body)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(f.body)
}

// HealthCheck asks a running server whether it is up (for Docker's HEALTHCHECK).
func HealthCheck(ctx context.Context, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return nil
}
