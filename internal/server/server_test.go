package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/config"
	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/store"
)

type fakeDeliver struct {
	mu  sync.Mutex
	got []notify.Event
}

func (f *fakeDeliver) Deliver(ctx context.Context, u *store.User, ev notify.Event, only string) []notify.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, ev)
	return []notify.Result{{Target: "push:1", Type: "push", Label: "fake", OK: true}}
}

type env struct {
	t     *testing.T
	ts    *httptest.Server
	srv   *Server
	st    *store.Store
	deliv *fakeDeliver
}

func newEnv(t *testing.T, vars map[string]string) *env {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	base := "http://" + ts.Listener.Addr().String()
	getenv := func(k string) string {
		if k == "ROUTINE_BASE_URL" {
			return base
		}
		return vars[k]
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg, warn := auth.NewRegistry(base, getenv)
	if len(warn) > 0 {
		t.Logf("provider warnings: %v", warn)
	}
	fd := &fakeDeliver{}
	static := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>Routine</title>")},
		"sw.js":                {Data: []byte("self.addEventListener('push',()=>{})")},
		"icons/i.svg":          {Data: []byte("<svg/>")},
		"manifest.webmanifest": {Data: []byte("{}")},
	}
	srv, err := New(Options{Config: cfg, Store: st, Auth: reg, Deliver: fd, VAPIDPublic: "BPUBLIC", Version: "test",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Static: static})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = srv
	ts.Start()
	t.Cleanup(func() { ts.Close(); st.Close() })
	return &env{t: t, ts: ts, srv: srv, st: st, deliv: fd}
}

type client struct {
	e    *env
	hc   *http.Client
	hdrs map[string]string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, hdrs: map[string]string{}, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

// do sends a request; body is JSON-encoded unless it is a string.
func (c *client) do(method, path string, body any) (int, map[string]any, *http.Response) {
	c.e.t.Helper()
	var r io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			r = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
	}
	u := path
	if !strings.HasPrefix(path, "http") {
		u = c.e.ts.URL + path
	}
	req, _ := http.NewRequest(method, u, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.hdrs {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m == nil {
		m = map[string]any{"_raw": string(raw)}
	}
	return resp.StatusCode, m, resp
}

func (c *client) must(want int, method, path string, body any) map[string]any {
	c.e.t.Helper()
	code, m, _ := c.do(method, path, body)
	if code != want {
		c.e.t.Fatalf("%s %s = %d, want %d: %v", method, path, code, want, m)
	}
	return m
}

func (c *client) signup(name string) map[string]any {
	return c.must(200, "POST", "/api/auth/signup", map[string]any{"username": name, "password": "correct horse",
		"timezone": "America/Chicago", "clock": "12"})
}

func TestLocalAccountAndBlocks(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	cfg := c.must(200, "GET", "/api/config", nil)
	if cfg["signup"] != true || cfg["local_login"] != true || cfg["vapid_public_key"] != "BPUBLIC" {
		t.Fatalf("config %v", cfg)
	}
	c.must(401, "GET", "/api/me", nil)
	me := c.signup("alex")
	if me["timezone"] != "America/Chicago" || me["clock"] != "12" || me["has_password"] != true {
		t.Fatalf("me %v", me)
	}
	c.must(409, "POST", "/api/auth/signup", map[string]any{"username": "ALEX", "password": "another one"})
	c.must(400, "POST", "/api/auth/signup", map[string]any{"username": "x", "password": "another one"})
	c.must(400, "POST", "/api/auth/signup", map[string]any{"username": "bob", "password": "short"})

	// settings are clamped
	me = c.must(200, "PATCH", "/api/me", map[string]any{"vibe_intensity": 140, "vibe_duration_ms": 20, "show_name": false})
	s := me["settings"].(map[string]any)
	if s["vibe_intensity"] != 100.0 || s["vibe_duration_ms"] != 100.0 || s["show_name"] != false {
		t.Fatalf("settings %v", s)
	}
	c.must(400, "PATCH", "/api/me", map[string]any{"timezone": "Mars/Olympus"})

	// blocks: create, defaults, validation
	big := c.must(201, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 360})
	if big["title"] != "Appointment" || big["duration_min"] != 60.0 || big["days"] != 127.0 || big["notify"] != true {
		t.Fatalf("big %v", big)
	}
	small := c.must(201, "POST", "/api/blocks", map[string]any{"kind": "small", "title": "  Take   meds ", "start_min": 450, "days": 62})
	if small["title"] != "Take meds" || small["duration_min"] != 15.0 {
		t.Fatalf("small %v", small)
	}
	moment := c.must(201, "POST", "/api/blocks", map[string]any{"kind": "moment", "title": "Leave", "start_min": 465, "duration_min": 40})
	if moment["duration_min"] != 0.0 {
		t.Fatalf("moment has a duration: %v", moment)
	}
	c.must(400, "POST", "/api/blocks", map[string]any{"kind": "huge", "start_min": 1})
	c.must(400, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 1440})
	c.must(400, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 10, "days": 0})
	c.must(400, "POST", "/api/blocks", map[string]any{"kind": "big"})
	late := c.must(201, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 1410, "duration_min": 120})
	if late["duration_min"] != 30.0 {
		t.Fatalf("a block must end by midnight: %v", late)
	}

	// drag (move), resize, switch kind
	id := fmt.Sprint(int(big["id"].(float64)))
	moved := c.must(200, "PATCH", "/api/blocks/"+id, map[string]any{"start_min": 375})
	if moved["start_min"] != 375.0 || moved["duration_min"] != 60.0 {
		t.Fatalf("moved %v", moved)
	}
	c.must(200, "PATCH", "/api/blocks/"+id, map[string]any{"duration_min": 45})
	sw := c.must(200, "PATCH", "/api/blocks/"+id, map[string]any{"kind": "small"})
	if sw["duration_min"] != 15.0 {
		t.Fatalf("switch kind: %v", sw)
	}
	c.must(404, "PATCH", "/api/blocks/999", map[string]any{"start_min": 1})

	list := c.must(200, "GET", "/api/blocks", nil)["blocks"].([]any)
	if len(list) != 4 {
		t.Fatalf("list %v", list)
	}

	// another user can't see or touch them
	o := e.client()
	o.signup("other")
	o.must(404, "PATCH", "/api/blocks/"+id, map[string]any{"start_min": 1})
	o.must(404, "DELETE", "/api/blocks/"+id, nil)
	if l := o.must(200, "GET", "/api/blocks", nil)["blocks"].([]any); len(l) != 0 {
		t.Fatalf("other user sees %v", l)
	}

	// export, then import into the other account
	code, _, resp := c.do("GET", "/api/export", nil)
	if code != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), "routine-") {
		t.Fatalf("export %d %v", code, resp.Header)
	}
	_, exp, _ := c.do("GET", "/api/export", nil)
	res := o.must(200, "POST", "/api/import", exp)
	if res["imported"] != 4.0 || res["skipped"] != 0.0 {
		t.Fatalf("import %v", res)
	}
	ome := o.must(200, "GET", "/api/me", nil)
	if ome["settings"].(map[string]any)["vibe_intensity"] != 100.0 {
		t.Fatalf("settings not imported: %v", ome)
	}
	exp["mode"] = "merge"
	o.must(200, "POST", "/api/import", exp)
	if l := o.must(200, "GET", "/api/blocks", nil)["blocks"].([]any); len(l) != 8 {
		t.Fatalf("merge gave %d blocks", len(l))
	}
	o.must(400, "POST", "/api/import", map[string]any{"app": "something-else", "blocks": []any{}})

	c.must(204, "DELETE", "/api/blocks/"+id, nil)
	c.must(404, "DELETE", "/api/blocks/"+id, nil)

	// log out, log in
	c.must(204, "POST", "/api/auth/logout", map[string]any{})
	c.must(401, "GET", "/api/me", nil)
	c.must(401, "POST", "/api/auth/login", map[string]any{"username": "alex", "password": "wrong password"})
	c.must(200, "POST", "/api/auth/login", map[string]any{"username": "Alex", "password": "correct horse"})
	c.must(200, "GET", "/api/me", nil)

	// delete the account
	c.must(400, "DELETE", "/api/me", map[string]any{"confirm": "yes"})
	c.must(204, "DELETE", "/api/me", map[string]any{"confirm": "delete"})
	c.must(401, "GET", "/api/me", nil)
	if n, _ := e.st.CountBlocks(context.Background(), 1); n != 0 {
		t.Fatalf("blocks left after delete: %d", n)
	}
}

func TestCrossSiteRequestsRefused(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.signup("casey")
	c.hdrs["Sec-Fetch-Site"] = "cross-site"
	c.must(403, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 1})
	delete(c.hdrs, "Sec-Fetch-Site")
	c.hdrs["Origin"] = "https://evil.example"
	c.must(403, "DELETE", "/api/me", map[string]any{"confirm": "delete"})
	delete(c.hdrs, "Origin")

	// a form post (text/plain) is refused even without the headers
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/blocks", strings.NewReader(`{"kind":"big","start_min":1}`))
	req.Header.Set("Content-Type", "text/plain")
	resp, _ := c.hc.Do(req)
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain POST = %d", resp.StatusCode)
	}
	c.hdrs["Sec-Fetch-Site"] = "same-origin"
	c.hdrs["Origin"] = e.ts.URL
	c.must(201, "POST", "/api/blocks", map[string]any{"kind": "big", "start_min": 1})
}

func TestLoginRateLimitAndClosedSignup(t *testing.T) {
	e := newEnv(t, map[string]string{"ROUTINE_SIGNUP": "closed"})
	c := e.client()
	if cfg := c.must(200, "GET", "/api/config", nil); cfg["signup"] != false {
		t.Fatalf("config %v", cfg)
	}
	c.must(403, "POST", "/api/auth/signup", map[string]any{"username": "dana", "password": "long enough"})
	limited := false
	for i := 0; i < 25; i++ {
		code, _, _ := c.do("POST", "/api/auth/login", map[string]any{"username": "nobody", "password": "guess guess"})
		if code == http.StatusTooManyRequests {
			limited = true
			break
		}
		if code != http.StatusUnauthorized {
			t.Fatalf("login = %d", code)
		}
	}
	if !limited {
		t.Fatal("no rate limit on logins")
	}
}

func TestWatchPairingAndSchedule(t *testing.T) {
	e := newEnv(t, nil)
	phone := e.client()
	phone.signup("pat")
	for _, b := range []map[string]any{
		{"kind": "big", "title": "Gym", "start_min": 0},
		{"kind": "moment", "title": "Pills", "start_min": 720},
		{"kind": "small", "title": "Quiet one", "start_min": 900, "notify": false},
	} {
		phone.must(201, "POST", "/api/blocks", b)
	}

	watch := e.client() // no cookies: a watch app
	start := watch.must(200, "POST", "/api/pair/start", map[string]any{"platform": "wearos", "name": "Pixel Watch"})
	code, poll := start["code"].(string), start["poll"].(string)
	if len(code) != 7 || code[3] != '-' || poll == "" || start["expires_in"] != 600.0 {
		t.Fatalf("start %v", start)
	}
	if st := watch.must(200, "POST", "/api/pair/poll", map[string]any{"poll": poll}); st["status"] != "pending" {
		t.Fatalf("poll %v", st)
	}
	watch.must(410, "POST", "/api/pair/poll", map[string]any{"poll": "nope"})
	phone.must(404, "POST", "/api/pair/approve", map[string]any{"code": "AAA-AAA"})
	ok := phone.must(200, "POST", "/api/pair/approve", map[string]any{"code": " " + strings.ToLower(code) + " "})
	if ok["name"] != "Pixel Watch" || ok["platform"] != "wearos" {
		t.Fatalf("approve %v", ok)
	}
	phone.must(404, "POST", "/api/pair/approve", map[string]any{"code": code}) // only once
	done := watch.must(200, "POST", "/api/pair/poll", map[string]any{"poll": poll})
	tok, _ := done["token"].(string)
	if done["status"] != "approved" || tok == "" || done["name"] != "pat" {
		t.Fatalf("poll %v", done)
	}
	watch.must(410, "POST", "/api/pair/poll", map[string]any{"poll": poll}) // token handed out once

	watch.must(401, "GET", "/api/watch/schedule", nil)
	watch.hdrs["Authorization"] = "Bearer " + tok
	sch := watch.must(200, "GET", "/api/watch/schedule?hours=48", nil)
	blocks, events := sch["blocks"].([]any), sch["events"].([]any)
	if len(blocks) != 3 || sch["timezone"] != "America/Chicago" || sch["v"] != 1.0 {
		t.Fatalf("schedule %v", sch)
	}
	if len(events) < 3 || len(events) > 5 { // 2 notifying blocks x ~2 days
		t.Fatalf("events %v", events)
	}
	first := events[0].(map[string]any)
	for _, ev := range events {
		if ev.(map[string]any)["title"] == "Quiet one" {
			t.Fatal("block with notifications off has events")
		}
	}
	if first["at"].(float64) < float64(time.Now().Unix()) {
		t.Fatalf("event in the past: %v", first)
	}
	settings := sch["settings"].(map[string]any)
	if settings["intensity"] != 70.0 || settings["duration_ms"] != 600.0 || settings["show_name"] != true {
		t.Fatalf("settings %v", settings)
	}

	// hiding names hides them from the watch completely
	phone.must(200, "PATCH", "/api/me", map[string]any{"show_name": false})
	sch = watch.must(200, "GET", "/api/watch/schedule", nil)
	raw, _ := json.Marshal(sch)
	if strings.Contains(string(raw), "Gym") || strings.Contains(string(raw), "Pills") {
		t.Fatalf("names leaked to the watch: %s", raw)
	}

	del := phone.must(200, "GET", "/api/delivery", nil)
	devs := del["devices"].([]any)
	if len(devs) != 1 || devs[0].(map[string]any)["name"] != "Pixel Watch" {
		t.Fatalf("devices %v", devs)
	}
	phone.must(204, "DELETE", fmt.Sprintf("/api/devices/%v", devs[0].(map[string]any)["id"]), nil)
	watch.must(401, "GET", "/api/watch/schedule", nil)

	// a watch can also unpair itself
	start = watch.must(200, "POST", "/api/pair/start", map[string]any{"platform": "wearos", "name": "Second"})
	phone.must(200, "POST", "/api/pair/approve", map[string]any{"code": start["code"]})
	done = watch.must(200, "POST", "/api/pair/poll", map[string]any{"poll": start["poll"]})
	watch.hdrs["Authorization"] = "Bearer " + done["token"].(string)
	watch.must(200, "GET", "/api/watch/schedule", nil)
	watch.must(204, "DELETE", "/api/watch/device", nil)
	watch.must(401, "GET", "/api/watch/schedule", nil)
	if devs := phone.must(200, "GET", "/api/delivery", nil)["devices"].([]any); len(devs) != 0 {
		t.Fatalf("devices after unpair %v", devs)
	}
}

func TestPushChannelsAndTest(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	c.signup("robin")
	key := base64.RawURLEncoding.EncodeToString(append([]byte{4}, bytes.Repeat([]byte{1}, 64)...))
	authKey := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 16))
	c.must(400, "POST", "/api/push", map[string]any{"endpoint": "https://push.example/x", "keys": map[string]string{"p256dh": "AAAA", "auth": authKey}})
	c.must(400, "POST", "/api/push", map[string]any{"endpoint": "javascript:alert(1)", "keys": map[string]string{"p256dh": key, "auth": authKey}})
	c.hdrs["User-Agent"] = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36"
	p := c.must(200, "POST", "/api/push", map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/abc", "keys": map[string]string{"p256dh": key, "auth": authKey}})
	if p["label"] != "Android · Chrome" || p["endpoint_hash"] == "" {
		t.Fatalf("push %v", p)
	}
	// same endpoint again: updated, not duplicated
	c.must(200, "POST", "/api/push", map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/abc", "keys": map[string]string{"p256dh": key, "auth": authKey}})

	c.must(400, "POST", "/api/channels", map[string]any{"type": "ntfy", "config": map[string]string{"url": "https://ntfy.sh"}})
	ch := c.must(201, "POST", "/api/channels", map[string]any{"type": "ntfy",
		"config": map[string]string{"url": "https://ntfy.sh/routine-test", "token": "tk_secret_value_1234"}})
	cfg := ch["config"].(map[string]any)
	if cfg["token"] != "••••1234" || cfg["url"] != "https://ntfy.sh/routine-test" {
		t.Fatalf("channel %v", ch)
	}
	cid := fmt.Sprint(ch["id"])
	upd := c.must(200, "PATCH", "/api/channels/"+cid, map[string]any{"enabled": false,
		"config": map[string]string{"url": "https://ntfy.sh/other", "token": "••••1234"}})
	if upd["enabled"] != false {
		t.Fatalf("update %v", upd)
	}
	stored, _ := e.st.GetChannel(context.Background(), 1, int64(ch["id"].(float64)))
	if stored.Config["token"] != "tk_secret_value_1234" || stored.Config["url"] != "https://ntfy.sh/other" {
		t.Fatalf("masked token overwrote the real one: %v", stored.Config)
	}

	del := c.must(200, "GET", "/api/delivery", nil)
	if len(del["push"].([]any)) != 1 || len(del["channels"].([]any)) != 1 {
		t.Fatalf("delivery %v", del)
	}
	raw, _ := json.Marshal(del)
	if strings.Contains(string(raw), "fcm.googleapis.com") || strings.Contains(string(raw), "tk_secret") {
		t.Fatalf("delivery list leaks endpoints or secrets: %s", raw)
	}

	res := c.must(200, "POST", "/api/test", map[string]any{})
	if len(res["results"].([]any)) != 1 || len(e.deliv.got) != 1 || !e.deliv.got[0].Test {
		t.Fatalf("test %v %v", res, e.deliv.got)
	}
	c.must(204, "DELETE", "/api/channels/"+cid, nil)
	c.must(204, "DELETE", fmt.Sprintf("/api/push/%v", p["id"]), nil)
}

// fakeOIDC is a tiny OpenID Connect provider: any code "code-<sub>" signs in <sub>.
func fakeOIDC(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint": srv.URL + "/token", "userinfo_endpoint": srv.URL + "/userinfo", "jwks_uri": srv.URL + "/jwks"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		sub := strings.TrimPrefix(r.Form.Get("code"), "code-")
		claims, _ := json.Marshal(map[string]any{"iss": srv.URL, "aud": "client-1", "sub": sub,
			"email": sub + "@example.com", "name": "Person " + sub, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
		b64 := base64.RawURLEncoding.EncodeToString
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-" + sub, "token_type": "Bearer", "expires_in": 3600,
			"id_token": b64([]byte(`{"alg":"RS256"}`)) + "." + b64(claims) + ".c2ln"})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		sub := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer at-")
		json.NewEncoder(w).Encode(map[string]string{"sub": sub, "email": sub + "@example.com", "name": "Person " + sub})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// oidcLogin runs the redirect dance as a browser would, with the provider
// answering code-<sub>. It returns where Routine sends the browser at the end.
func (c *client) oidcLogin(path, sub string, tamper bool) string {
	c.e.t.Helper()
	code, _, resp := c.do("GET", path, nil)
	if code != http.StatusFound {
		c.e.t.Fatalf("start = %d", code)
	}
	authURL, _ := url.Parse(resp.Header.Get("Location"))
	q := authURL.Query()
	if q.Get("client_id") != "client-1" || q.Get("state") == "" {
		c.e.t.Fatalf("authorize URL %v", authURL)
	}
	state := q.Get("state")
	if tamper {
		state = "forged"
	}
	cb := q.Get("redirect_uri") + "?" + url.Values{"code": {"code-" + sub}, "state": {state}}.Encode()
	code, _, resp = c.do("GET", cb, nil)
	if code != http.StatusSeeOther {
		c.e.t.Fatalf("callback = %d", code)
	}
	return resp.Header.Get("Location")
}

func TestOpenIDConnectSignIn(t *testing.T) {
	idp := fakeOIDC(t)
	e := newEnv(t, map[string]string{"ROUTINE_OIDC_ISSUER": idp.URL, "ROUTINE_OIDC_CLIENT_ID": "client-1",
		"ROUTINE_OIDC_CLIENT_SECRET": "s3cret", "ROUTINE_OIDC_LABEL": "Family SSO"})
	c := e.client()
	cfg := c.must(200, "GET", "/api/config", nil)
	provs := cfg["providers"].([]any)
	if len(provs) != 1 || provs[0].(map[string]any)["label"] != "Family SSO" {
		t.Fatalf("providers %v", provs)
	}

	if loc := c.oidcLogin("/auth/oidc", "u1", true); !strings.Contains(loc, "auth-error") {
		t.Fatalf("forged state accepted: %s", loc)
	}
	c.must(401, "GET", "/api/me", nil)

	if loc := c.oidcLogin("/auth/oidc", "u1", false); loc != "/" {
		t.Fatalf("login went to %s", loc)
	}
	me := c.must(200, "GET", "/api/me", nil)
	ids := me["identities"].([]any)
	if me["name"] != "Person u1" || me["email"] != "u1@example.com" || len(ids) != 1 ||
		ids[0].(map[string]any)["label"] != "Family SSO" {
		t.Fatalf("me %v", me)
	}
	firstID := me["id"]

	// the same person again, in another browser: same account
	c2 := e.client()
	c2.oidcLogin("/auth/oidc", "u1", false)
	if me2 := c2.must(200, "GET", "/api/me", nil); me2["id"] != firstID {
		t.Fatalf("second sign-in made a new account: %v", me2)
	}

	// a callback without the flow cookie (another browser) fails
	c3 := e.client()
	_, _, resp := c3.do("GET", "/auth/oidc/callback?code=code-u1&state=x", nil)
	if !strings.Contains(resp.Header.Get("Location"), "auth-error") {
		t.Fatal("callback without the flow cookie accepted")
	}

	// link a second identity to a password account, then unlink
	p := e.client()
	p.signup("sam")
	if loc := p.oidcLogin("/auth/oidc?link=1", "u2", false); loc != "/#settings" {
		t.Fatalf("link went to %s", loc)
	}
	me = p.must(200, "GET", "/api/me", nil)
	if len(me["identities"].([]any)) != 1 || me["email"] != "u2@example.com" {
		t.Fatalf("not linked: %v", me)
	}
	// u1 belongs to someone else: linking it is refused
	if loc := p.oidcLogin("/auth/oidc?link=1", "u1", false); !strings.Contains(loc, "auth-error") {
		t.Fatalf("stole another account's identity: %s", loc)
	}
	p.must(200, "DELETE", "/api/me/identities/oidc/u2", nil)
	// u1's only sign-in method can't be removed
	c.must(409, "DELETE", "/api/me/identities/oidc/u1", nil)
}

func TestOpenIDConnectClosedAndAllowlist(t *testing.T) {
	idp := fakeOIDC(t)
	e := newEnv(t, map[string]string{"ROUTINE_OIDC_ISSUER": idp.URL, "ROUTINE_OIDC_CLIENT_ID": "client-1",
		"ROUTINE_OIDC_CLIENT_SECRET": "s", "ROUTINE_ALLOWED_EMAILS": "friend@example.com,@family.example"})
	c := e.client()
	if loc := c.oidcLogin("/auth/oidc", "stranger", false); !strings.Contains(loc, "invited") {
		t.Fatalf("stranger signed up: %s", loc)
	}
	if loc := c.oidcLogin("/auth/oidc", "friend", false); loc != "/" {
		t.Fatalf("invited friend refused: %s", loc)
	}
	// password sign-up is off in allowlist mode
	c.must(403, "POST", "/api/auth/signup", map[string]any{"username": "zed", "password": "long enough"})
}

func TestStaticAndHeaders(t *testing.T) {
	e := newEnv(t, nil)
	c := e.client()
	code, m, resp := c.do("GET", "/", nil)
	if code != 200 || !strings.Contains(m["_raw"].(string), "Routine") {
		t.Fatalf("index %d", code)
	}
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("headers %v", resp.Header)
	}
	etag := resp.Header.Get("ETag")
	req, _ := http.NewRequest("GET", e.ts.URL+"/", nil)
	req.Header.Set("If-None-Match", etag)
	r2, _ := c.hc.Do(req)
	if r2.StatusCode != http.StatusNotModified {
		t.Fatalf("ETag not honoured: %d", r2.StatusCode)
	}
	_, _, sw := c.do("GET", "/sw.js", nil)
	if !strings.HasPrefix(sw.Header.Get("Content-Type"), "text/javascript") || sw.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("sw.js headers %v", sw.Header)
	}
	_, _, mf := c.do("GET", "/manifest.webmanifest", nil)
	if mf.Header.Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest type %q", mf.Header.Get("Content-Type"))
	}
	c.must(404, "GET", "/nope.html", nil)
	c.must(404, "GET", "/api/nope", nil)
	if code, _, _ := c.do("GET", "/healthz", nil); code != 200 {
		t.Fatal("healthz")
	}
	host, port, _ := net.SplitHostPort(e.ts.Listener.Addr().String())
	if err := HealthCheck(context.Background(), net.JoinHostPort(host, port)); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
}

func TestEmailVerified(t *testing.T) {
	for _, c := range []struct {
		raw  map[string]any
		want bool
	}{
		{nil, true},
		{map[string]any{"email_verified": true}, true},
		{map[string]any{"email_verified": false}, false},
		{map[string]any{"email_verified": "false"}, false},
		{map[string]any{"email_verified": "TRUE"}, true},
		{map[string]any{"verified_email": false}, false},
		{map[string]any{"verified": false}, false},
		{map[string]any{"name": "x"}, true},
	} {
		if got := emailVerified(c.raw); got != c.want {
			t.Errorf("emailVerified(%v) = %v, want %v", c.raw, got, c.want)
		}
	}
}
