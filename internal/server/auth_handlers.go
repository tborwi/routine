package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/store"
)

type configResp struct {
	Version       string               `json:"version"`
	Providers     []auth.ProviderInfo  `json:"providers"`
	LocalLogin    bool                 `json:"local_login"`
	Signup        bool                 `json:"signup"` // local sign-up allowed
	VAPIDPublic   string               `json:"vapid_public_key"`
	ChannelTypes  []notify.ChannelType `json:"channel_types"`
	MinDurationMs int                  `json:"min_duration_ms"`
	MaxDurationMs int                  `json:"max_duration_ms"`
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, configResp{
		Version:       s.Version,
		Providers:     s.Auth.List(),
		LocalLogin:    s.Config.LocalLogin,
		Signup:        s.Config.LocalLogin && s.Config.Signup == "open",
		VAPIDPublic:   s.VAPIDPublic,
		ChannelTypes:  notify.ChannelTypeList(),
		MinDurationMs: notify.MinDurationMs,
		MaxDurationMs: notify.MaxDurationMs,
	})
}

// newUser fills the defaults of a fresh account.
func (s *Server) newUser(name, email, tz, clock string) *store.User {
	u := &store.User{Name: clip(name, 80), Email: clip(email, 200), Timezone: "UTC", TZAuto: true, Clock: "24",
		VibeIntensity: 70, VibeDuration: 600, ShowName: true, CreatedAt: s.Now().Unix()}
	if validTZ(tz) {
		u.Timezone = tz
	}
	if clock == "12" {
		u.Clock = "12"
	}
	return u
}

func validTZ(tz string) bool {
	if tz == "" || tz == "Local" || len(tz) > 64 {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	for utf8.RuneCountInString(s) > n {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
	Clock    string `json:"clock"`
}

func (s *Server) handleSignup(w http.ResponseWriter, r *http.Request) {
	if !s.Config.LocalLogin {
		writeErr(w, http.StatusNotFound, "username sign-in is turned off on this server")
		return
	}
	if s.Config.Signup != "open" {
		writeErr(w, http.StatusForbidden, "sign-ups are closed on this server")
		return
	}
	if !s.authLimit.allow("ip:" + s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	var in credentials
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if !auth.ValidUsername(in.Username) {
		writeErr(w, http.StatusBadRequest, "username: 3-40 letters, digits or . _ - @")
		return
	}
	if !auth.ValidPassword(in.Password) {
		writeErr(w, http.StatusBadRequest, "password: at least 8 characters")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		s.internal(w, err)
		return
	}
	name := in.Name
	if strings.TrimSpace(name) == "" {
		name = in.Username
	}
	u := s.newUser(name, "", in.Timezone, in.Clock)
	u.Username, u.PasswordHash = in.Username, hash
	if err := s.Store.CreateUser(r.Context(), u); errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "that username is taken")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		s.internal(w, err)
		return
	}
	s.Log.Info("account created", "user", u.ID, "method", "password")
	s.writeMe(w, r, u)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.Config.LocalLogin {
		writeErr(w, http.StatusNotFound, "username sign-in is turned off on this server")
		return
	}
	var in credentials
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if !s.authLimit.allow("ip:"+s.clientIP(r)) || !s.authLimit.allow("user:"+strings.ToLower(in.Username)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	u, err := s.Store.UserByUsername(r.Context(), in.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, err)
		return
	}
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	}
	if !auth.CheckPassword(hash, in.Password) || u == nil {
		writeErr(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		s.internal(w, err)
		return
	}
	s.writeMe(w, r, u)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.Store.DeleteSession(r.Context(), auth.HashToken(c.Value))
	}
	http.SetCookie(w, s.cookie(sessionCookie, "", -1, http.SameSiteLaxMode, "/"))
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------- identity providers

// authFail sends the browser back to the app with a message to show.
func (s *Server) authFail(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/#auth-error="+url.QueryEscape(msg), http.StatusSeeOther)
}

// flowSameSite: Apple posts the callback from its own site, so the flow
// cookie must be sent on a cross-site POST. That needs SameSite=None, which
// browsers only accept on Secure cookies.
func (s *Server) flowSameSite() http.SameSite {
	if s.Config.Secure() {
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("provider")
	p, _, err := s.Auth.Get(id)
	if err != nil {
		s.Log.Warn("sign-in provider unavailable", "provider", id, "err", err)
		s.authFail(w, r, "That sign-in method is not available right now.")
		return
	}
	var linkUser int64
	if r.URL.Query().Get("link") == "1" {
		u, _ := s.currentUser(r)
		if u == nil {
			s.authFail(w, r, "Sign in first, then link another account.")
			return
		}
		linkUser = u.ID
	}
	state, browser := auth.NewToken(), auth.NewToken()
	sess, err := p.BeginAuth(state)
	if err != nil {
		s.Log.Warn("begin sign-in", "provider", id, "err", err)
		s.authFail(w, r, "Could not reach "+s.Auth.Label(id)+".")
		return
	}
	authURL, err := sess.GetAuthURL()
	if err != nil {
		s.Log.Warn("sign-in URL", "provider", id, "err", err)
		s.authFail(w, r, "Could not reach "+s.Auth.Label(id)+".")
		return
	}
	if err := s.Store.SaveFlow(r.Context(), &store.Flow{BrowserHash: auth.HashToken(browser), State: state,
		Provider: id, Session: sess.Marshal(), LinkUserID: linkUser, CreatedAt: s.Now().Unix()}); err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, s.cookie(flowCookie, browser, 900, s.flowSameSite(), "/auth/"))
	http.Redirect(w, r, authURL, http.StatusFound)
}

// appleUser is the "user" form field Apple posts on the first sign-in only.
type appleUser struct {
	Name struct {
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
	} `json:"name"`
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("provider")
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.authFail(w, r, "The sign-in answer could not be read.")
		return
	}
	http.SetCookie(w, s.cookie(flowCookie, "", -1, s.flowSameSite(), "/auth/"))
	c, err := r.Cookie(flowCookie)
	if err != nil || c.Value == "" {
		s.authFail(w, r, "Sign-in expired or was started in another browser. Please try again.")
		return
	}
	flow, err := s.Store.TakeFlow(ctx, auth.HashToken(c.Value))
	if err != nil || flow.Provider != id || s.Now().Unix()-flow.CreatedAt > 900 {
		s.authFail(w, r, "Sign-in expired. Please try again.")
		return
	}
	if e := r.Form.Get("error"); e != "" {
		msg := "Sign-in was cancelled."
		if e != "access_denied" && e != "user_cancelled_authorize" {
			msg = s.Auth.Label(id) + " refused the sign-in (" + clip(e, 60) + ")."
		}
		s.authFail(w, r, msg)
		return
	}
	p, oauth1, err := s.Auth.Get(id)
	if err != nil {
		s.authFail(w, r, "That sign-in method is not available right now.")
		return
	}
	if !oauth1 && subtle.ConstantTimeCompare([]byte(r.Form.Get("state")), []byte(flow.State)) != 1 {
		s.authFail(w, r, "Sign-in check failed (state). Please try again.")
		return
	}
	sess, err := p.UnmarshalSession(flow.Session)
	if err != nil {
		s.internal(w, err)
		return
	}
	if _, err := sess.Authorize(p, r.Form); err != nil {
		s.Log.Warn("sign-in authorize", "provider", id, "err", err)
		s.authFail(w, r, s.Auth.Label(id)+" sign-in failed. Please try again.")
		return
	}
	gu, err := p.FetchUser(sess)
	if err != nil || gu.UserID == "" {
		s.Log.Warn("sign-in fetch user", "provider", id, "err", err)
		s.authFail(w, r, "Could not read your "+s.Auth.Label(id)+" profile.")
		return
	}
	name := gu.Name
	if name == "" {
		name = strings.TrimSpace(gu.FirstName + " " + gu.LastName)
	}
	if raw := r.Form.Get("user"); name == "" && raw != "" { // Apple, first sign-in
		var au appleUser
		if json.Unmarshal([]byte(raw), &au) == nil {
			name = strings.TrimSpace(au.Name.FirstName + " " + au.Name.LastName)
		}
	}
	if name == "" {
		name = gu.NickName
	}
	if name == "" && gu.Email != "" {
		name = strings.Split(gu.Email, "@")[0]
	}
	ident := &store.Identity{Provider: id, Subject: gu.UserID, Email: clip(gu.Email, 200), Name: clip(name, 80),
		CreatedAt: s.Now().Unix()}

	existing, err := s.Store.FindIdentity(ctx, id, gu.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, err)
		return
	}

	if flow.LinkUserID != 0 { // linking another sign-in method to a signed-in account
		cur, _ := s.currentUser(r)
		if cur == nil || cur.ID != flow.LinkUserID {
			s.authFail(w, r, "Sign in again, then link the account.")
			return
		}
		switch {
		case existing != nil && existing.UserID != cur.ID:
			s.authFail(w, r, "That "+s.Auth.Label(id)+" account already belongs to another Routine account.")
			return
		case existing == nil:
			ident.UserID = cur.ID
			if err := s.Store.AddIdentity(ctx, ident); err != nil {
				s.internal(w, err)
				return
			}
			if cur.Email == "" && ident.Email != "" {
				cur.Email = ident.Email
				_ = s.Store.UpdateUser(ctx, cur)
			}
		}
		http.Redirect(w, r, "/#settings", http.StatusSeeOther)
		return
	}

	if existing != nil {
		if err := s.startSession(w, r, existing.UserID); err != nil {
			s.internal(w, err)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	switch s.Config.Signup {
	case "closed":
		s.authFail(w, r, "Sign-ups are closed on this server.")
		return
	case "allowlist":
		if !s.Config.EmailAllowed(gu.Email) || !emailVerified(gu.RawData) {
			s.authFail(w, r, "This server only accepts invited email addresses.")
			return
		}
	}
	u := s.newUser(name, gu.Email, "", "")
	if err := s.Store.CreateUser(ctx, u); err != nil {
		s.internal(w, err)
		return
	}
	ident.UserID = u.ID
	if err := s.Store.AddIdentity(ctx, ident); err != nil {
		_ = s.Store.DeleteUser(ctx, u.ID)
		s.internal(w, err)
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		s.internal(w, err)
		return
	}
	s.Log.Info("account created", "user", u.ID, "method", id)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// emailVerified is false only when the provider says the address is not
// verified (OpenID Connect "email_verified", Google's "verified_email",
// Discord's "verified"). Providers that say nothing are trusted.
func emailVerified(raw map[string]any) bool {
	for _, k := range []string{"email_verified", "verified_email", "verified"} {
		switch v := raw[k].(type) {
		case bool:
			return v
		case string:
			return strings.EqualFold(v, "true")
		}
	}
	return true
}
