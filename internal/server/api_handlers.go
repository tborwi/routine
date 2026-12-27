package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/store"
)

// ---------------------------------------------------------------- account

type settingsJSON struct {
	VibeIntensity  int  `json:"vibe_intensity"`
	VibeDurationMs int  `json:"vibe_duration_ms"`
	ShowName       bool `json:"show_name"`
}

type identityJSON struct {
	Provider  string `json:"provider"`
	Label     string `json:"label"`
	Subject   string `json:"subject"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
}

type meJSON struct {
	ID          int64          `json:"id"`
	Name        string         `json:"name"`
	Email       string         `json:"email"`
	Username    string         `json:"username"`
	HasPassword bool           `json:"has_password"`
	Timezone    string         `json:"timezone"`
	TZAuto      bool           `json:"tz_auto"`
	Clock       string         `json:"clock"`
	Settings    settingsJSON   `json:"settings"`
	Identities  []identityJSON `json:"identities"`
	CreatedAt   int64          `json:"created_at"`
}

func (s *Server) writeMe(w http.ResponseWriter, r *http.Request, u *store.User) {
	ids, err := s.Store.ListIdentities(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := meJSON{ID: u.ID, Name: u.Name, Email: u.Email, Username: u.Username, HasPassword: u.PasswordHash != "",
		Timezone: u.Timezone, TZAuto: u.TZAuto, Clock: u.Clock, CreatedAt: u.CreatedAt,
		Settings:   settingsJSON{VibeIntensity: u.VibeIntensity, VibeDurationMs: u.VibeDuration, ShowName: u.ShowName},
		Identities: []identityJSON{}}
	for _, i := range ids {
		out.Identities = append(out.Identities, identityJSON{Provider: i.Provider, Label: s.Auth.Label(i.Provider),
			Subject: i.Subject, Email: i.Email, Name: i.Name, CreatedAt: i.CreatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, u *store.User) { s.writeMe(w, r, u) }

func clampInt(v, lo, hi int) int { return max(lo, min(hi, v)) }

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Name           *string `json:"name"`
		Timezone       *string `json:"timezone"`
		TZAuto         *bool   `json:"tz_auto"`
		Clock          *string `json:"clock"`
		VibeIntensity  *int    `json:"vibe_intensity"`
		VibeDurationMs *int    `json:"vibe_duration_ms"`
		ShowName       *bool   `json:"show_name"`
	}
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	if in.Name != nil {
		u.Name = clip(*in.Name, 80)
	}
	if in.Timezone != nil {
		if !validTZ(*in.Timezone) {
			writeErr(w, http.StatusBadRequest, "unknown time zone")
			return
		}
		u.Timezone = *in.Timezone
	}
	if in.TZAuto != nil {
		u.TZAuto = *in.TZAuto
	}
	if in.Clock != nil {
		if *in.Clock != "12" && *in.Clock != "24" {
			writeErr(w, http.StatusBadRequest, "clock must be 12 or 24")
			return
		}
		u.Clock = *in.Clock
	}
	if in.VibeIntensity != nil {
		u.VibeIntensity = clampInt(*in.VibeIntensity, 0, 100)
	}
	if in.VibeDurationMs != nil {
		u.VibeDuration = clampInt(*in.VibeDurationMs, notify.MinDurationMs, notify.MaxDurationMs)
	}
	if in.ShowName != nil {
		u.ShowName = *in.ShowName
	}
	if err := s.Store.UpdateUser(r.Context(), u); err != nil {
		s.internal(w, err)
		return
	}
	s.writeMe(w, r, u)
}

func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &in, 1<<10) {
		return
	}
	if in.Confirm != "delete" {
		writeErr(w, http.StatusBadRequest, `send {"confirm":"delete"} to delete your account and everything in it`)
		return
	}
	if err := s.Store.DeleteUser(r.Context(), u.ID); err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, s.cookie(sessionCookie, "", -1, http.SameSiteLaxMode, "/"))
	s.Log.Info("account deleted", "user", u.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetPassword(w http.ResponseWriter, r *http.Request, u *store.User) {
	if !s.Config.LocalLogin {
		writeErr(w, http.StatusNotFound, "username sign-in is turned off on this server")
		return
	}
	var in struct {
		Username        string `json:"username"`
		Password        string `json:"password"`
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	if !s.authLimit.allow("user:" + strconv.FormatInt(u.ID, 10)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	if u.PasswordHash != "" && !auth.CheckPassword(u.PasswordHash, in.CurrentPassword) {
		writeErr(w, http.StatusForbidden, "current password is wrong")
		return
	}
	if name := strings.TrimSpace(in.Username); name != "" {
		if !auth.ValidUsername(name) {
			writeErr(w, http.StatusBadRequest, "username: 3-40 letters, digits or . _ - @")
			return
		}
		u.Username = name
	}
	if u.Username == "" {
		writeErr(w, http.StatusBadRequest, "choose a username")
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
	u.PasswordHash = hash
	if err := s.Store.UpdateUser(r.Context(), u); errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "that username is taken")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	_, keep := s.currentUser(r)
	_ = s.Store.DeleteUserSessions(r.Context(), u.ID, keep) // sign out everywhere else
	s.writeMe(w, r, u)
}

func (s *Server) handleUnlink(w http.ResponseWriter, r *http.Request, u *store.User) {
	ids, err := s.Store.ListIdentities(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	if len(ids) <= 1 && u.PasswordHash == "" {
		writeErr(w, http.StatusConflict, "this is your only way to sign in: link another first")
		return
	}
	if err := s.Store.DeleteIdentity(r.Context(), u.ID, r.PathValue("provider"), r.PathValue("subject")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not linked")
			return
		}
		s.internal(w, err)
		return
	}
	s.writeMe(w, r, u)
}

// ---------------------------------------------------------------- blocks

type blockIn struct {
	Kind        *string `json:"kind"`
	Title       *string `json:"title"`
	StartMin    *int    `json:"start_min"`
	DurationMin *int    `json:"duration_min"`
	Days        *int    `json:"days"`
	Notify      *bool   `json:"notify"`
}

func (in blockIn) apply(b *store.Block) {
	if in.Kind != nil {
		b.Kind = *in.Kind
	}
	if in.Title != nil {
		b.Title = *in.Title
	}
	if in.StartMin != nil {
		b.StartMin = *in.StartMin
	}
	if in.DurationMin != nil {
		b.DurationMin = *in.DurationMin
	}
	if in.Days != nil {
		b.Days = *in.Days
	}
	if in.Notify != nil {
		b.Notify = *in.Notify
	}
}

// DefaultDuration is the length a new block of a kind gets.
func DefaultDuration(kind string) int {
	switch kind {
	case "big":
		return 60
	case "small":
		return 15
	}
	return 0
}

// normalizeBlock checks a block and fixes what can be fixed.
func normalizeBlock(b *store.Block) error {
	switch b.Kind {
	case "big", "small", "moment":
	default:
		return errors.New("kind must be big, small or moment")
	}
	b.Title = clip(strings.Join(strings.Fields(b.Title), " "), 120)
	if b.StartMin < 0 || b.StartMin > 1439 {
		return errors.New("start_min must be 0..1439 (minutes after midnight)")
	}
	if b.Kind == "moment" {
		b.DurationMin = 0
	} else {
		if b.DurationMin <= 0 {
			b.DurationMin = DefaultDuration(b.Kind)
		}
		b.DurationMin = max(1, min(b.DurationMin, 1440-b.StartMin))
	}
	if b.Days < 1 || b.Days > 127 {
		return errors.New("days: pick at least one day (bit mask, Sunday = 1 ... Saturday = 64)")
	}
	return nil
}

func (s *Server) handleListBlocks(w http.ResponseWriter, r *http.Request, u *store.User) {
	blocks, err := s.Store.ListBlocks(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocks": blocks, "rev": u.Rev})
}

func (s *Server) handleCreateBlock(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in blockIn
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	if in.Kind == nil || in.StartMin == nil {
		writeErr(w, http.StatusBadRequest, "kind and start_min are required")
		return
	}
	n, err := s.Store.CountBlocks(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	if n >= maxBlocks {
		writeErr(w, http.StatusConflict, fmt.Sprintf("a routine can hold %d blocks", maxBlocks))
		return
	}
	now := s.Now().Unix()
	b := store.Block{UserID: u.ID, Days: 127, Notify: true, CreatedAt: now, UpdatedAt: now}
	in.apply(&b)
	if in.Title == nil {
		b.Title = notify.KindLabel(b.Kind)
	}
	if err := normalizeBlock(&b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.CreateBlock(r.Context(), &b); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleUpdateBlock(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such block")
		return
	}
	var in blockIn
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	b, err := s.Store.GetBlock(r.Context(), u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such block")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	oldKind := b.Kind
	in.apply(&b)
	if b.Kind != oldKind && in.DurationMin == nil { // switching kind: take its usual length
		b.DurationMin = DefaultDuration(b.Kind)
	}
	if err := normalizeBlock(&b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	b.UpdatedAt = s.Now().Unix()
	if err := s.Store.UpdateBlock(r.Context(), &b); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleDeleteBlock(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such block")
		return
	}
	if err := s.Store.DeleteBlock(r.Context(), u.ID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such block")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------- export / import

// ExportDoc is the file format of an exported routine (docs/API.md).
type ExportDoc struct {
	App        string        `json:"app"`
	Version    int           `json:"version"`
	ExportedAt string        `json:"exported_at"`
	Timezone   string        `json:"timezone,omitempty"`
	Settings   *settingsJSON `json:"settings,omitempty"`
	Blocks     []store.Block `json:"blocks"`
	Mode       string        `json:"mode,omitempty"` // import only: replace (default) or merge
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, u *store.User) {
	blocks, err := s.Store.ListBlocks(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	now := s.Now()
	w.Header().Set("Content-Disposition", `attachment; filename="routine-`+now.Format("2006-01-02")+`.json"`)
	writeJSON(w, http.StatusOK, ExportDoc{App: "routine", Version: 1, ExportedAt: now.UTC().Format(time.RFC3339),
		Timezone: u.Timezone, Blocks: blocks,
		Settings: &settingsJSON{VibeIntensity: u.VibeIntensity, VibeDurationMs: u.VibeDuration, ShowName: u.ShowName}})
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in ExportDoc
	if !readJSON(w, r, &in, 1<<20) {
		return
	}
	if in.App != "" && in.App != "routine" {
		writeErr(w, http.StatusBadRequest, "this is not a Routine export")
		return
	}
	replace := in.Mode != "merge"
	if len(in.Blocks) > maxBlocks {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("a routine can hold %d blocks", maxBlocks))
		return
	}
	if !replace {
		n, err := s.Store.CountBlocks(r.Context(), u.ID)
		if err != nil {
			s.internal(w, err)
			return
		}
		if n+len(in.Blocks) > maxBlocks {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("a routine can hold %d blocks", maxBlocks))
			return
		}
	}
	good := make([]store.Block, 0, len(in.Blocks))
	skipped := 0
	for _, b := range in.Blocks {
		if b.Days == 0 {
			b.Days = 127
		}
		if err := normalizeBlock(&b); err != nil {
			skipped++
			continue
		}
		good = append(good, b)
	}
	if err := s.Store.ImportBlocks(r.Context(), u.ID, good, replace, s.Now().Unix()); err != nil {
		s.internal(w, err)
		return
	}
	if in.Settings != nil {
		u.VibeIntensity = clampInt(in.Settings.VibeIntensity, 0, 100)
		u.VibeDuration = clampInt(in.Settings.VibeDurationMs, notify.MinDurationMs, notify.MaxDurationMs)
		u.ShowName = in.Settings.ShowName
		if err := s.Store.UpdateUser(r.Context(), u); err != nil {
			s.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": len(good), "skipped": skipped})
}

// ---------------------------------------------------------------- delivery targets

func (s *Server) handleDelivery(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	subs, err := s.Store.ListPushSubs(ctx, u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	chans, err := s.Store.ListChannels(ctx, u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	devices, err := s.Store.ListDevices(ctx, u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	for i := range chans {
		chans[i].Config = notify.MaskConfig(chans[i].Type, chans[i].Config)
	}
	// Each browser finds its own subscription by endpoint hash, without the
	// server ever sending endpoints back.
	type pushJSON struct {
		store.PushSub
		Hash string `json:"endpoint_hash"`
	}
	ps := make([]pushJSON, 0, len(subs))
	for _, p := range subs {
		ps = append(ps, pushJSON{p, endpointHash(p.Endpoint)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"push": ps, "channels": chans, "devices": devices})
}

func endpointHash(e string) string {
	h := auth.HashToken(e)
	return base64.RawURLEncoding.EncodeToString(h[:12])
}

func (s *Server) handleAddPush(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Label string `json:"label"`
	}
	if !readJSON(w, r, &in, 8<<10) {
		return
	}
	eu, err := url.Parse(in.Endpoint)
	if err != nil || (eu.Scheme != "https" && eu.Scheme != "http") || eu.Host == "" || len(in.Endpoint) > 1000 {
		writeErr(w, http.StatusBadRequest, "endpoint must be the push service URL")
		return
	}
	if k, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.Keys.P256dh, "=")); err != nil || len(k) != 65 {
		writeErr(w, http.StatusBadRequest, "keys.p256dh must be a P-256 public key")
		return
	}
	if k, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(in.Keys.Auth, "=")); err != nil || len(k) != 16 {
		writeErr(w, http.StatusBadRequest, "keys.auth must be 16 bytes")
		return
	}
	subs, err := s.Store.ListPushSubs(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	known := false
	for _, p := range subs {
		known = known || p.Endpoint == in.Endpoint
	}
	if !known && len(subs) >= maxPushSubs {
		writeErr(w, http.StatusConflict, fmt.Sprintf("at most %d phones and browsers: remove an old one", maxPushSubs))
		return
	}
	label := clip(in.Label, 60)
	if label == "" {
		label = deviceLabel(r.UserAgent())
	}
	p := &store.PushSub{UserID: u.ID, Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth,
		Label: label, CreatedAt: s.Now().Unix()}
	if err := s.Store.SavePushSub(r.Context(), p); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": p.ID, "label": p.Label, "endpoint_hash": endpointHash(p.Endpoint)})
}

func (s *Server) handleDeletePush(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such subscription")
		return
	}
	if err := s.Store.DeletePushSub(r.Context(), u.ID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such subscription")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deviceLabel guesses "Android · Chrome" from a User-Agent.
func deviceLabel(ua string) string {
	osName := "Device"
	switch {
	case strings.Contains(ua, "iPhone"):
		osName = "iPhone"
	case strings.Contains(ua, "iPad"):
		osName = "iPad"
	case strings.Contains(ua, "Android"):
		osName = "Android"
	case strings.Contains(ua, "CrOS"):
		osName = "Chromebook"
	case strings.Contains(ua, "Windows"):
		osName = "Windows"
	case strings.Contains(ua, "Macintosh"):
		osName = "Mac"
	case strings.Contains(ua, "Linux"):
		osName = "Linux"
	}
	browser := "Browser"
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "SamsungBrowser"):
		browser = "Samsung Internet"
	case strings.Contains(ua, "OPR/"):
		browser = "Opera"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"), strings.Contains(ua, "CriOS"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	return osName + " · " + browser
}

type channelIn struct {
	Type    string            `json:"type"`
	Label   *string           `json:"label"`
	Config  map[string]string `json:"config"`
	Enabled *bool             `json:"enabled"`
}

func (s *Server) handleAddChannel(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in channelIn
	if !readJSON(w, r, &in, 16<<10) {
		return
	}
	cfg, err := notify.ValidateConfig(in.Type, in.Config)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	chans, err := s.Store.ListChannels(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	if len(chans) >= maxChannels {
		writeErr(w, http.StatusConflict, fmt.Sprintf("at most %d channels", maxChannels))
		return
	}
	c := &store.Channel{UserID: u.ID, Type: in.Type, Config: cfg, Enabled: true, CreatedAt: s.Now().Unix()}
	if in.Label != nil {
		c.Label = clip(*in.Label, 60)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if err := s.Store.CreateChannel(r.Context(), c); err != nil {
		s.internal(w, err)
		return
	}
	c.Config = notify.MaskConfig(c.Type, c.Config)
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such channel")
		return
	}
	var in channelIn
	if !readJSON(w, r, &in, 16<<10) {
		return
	}
	c, err := s.Store.GetChannel(r.Context(), u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such channel")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	if in.Config != nil {
		cfg, err := notify.ValidateConfig(c.Type, notify.MergeConfig(c.Type, c.Config, in.Config))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		c.Config = cfg
	}
	if in.Label != nil {
		c.Label = clip(*in.Label, 60)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if err := s.Store.UpdateChannel(r.Context(), &c); err != nil {
		s.internal(w, err)
		return
	}
	c.Config = notify.MaskConfig(c.Type, c.Config)
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such channel")
		return
	}
	if err := s.Store.DeleteChannel(r.Context(), u.ID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such channel")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTest(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Target string `json:"target"`
	}
	if !readJSON(w, r, &in, 1<<10) {
		return
	}
	if !s.testLimit.allow("user:" + strconv.FormatInt(u.ID, 10)) {
		writeErr(w, http.StatusTooManyRequests, "that's a lot of test buzzes: wait a few minutes")
		return
	}
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := s.Now().In(loc)
	ev := notify.Event{Kind: "test", Test: true, At: now, StartMin: now.Hour()*60 + now.Minute()}
	results := s.Deliver.Deliver(r.Context(), u, ev, in.Target)
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

// ---------------------------------------------------------------- watch pairing (phone side)

func (s *Server) handleApprovePair(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in, 1<<10) {
		return
	}
	if !s.pairLimit.allow("approve:" + strconv.FormatInt(u.ID, 10)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	devices, err := s.Store.ListDevices(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	if len(devices) >= maxDevices {
		writeErr(w, http.StatusConflict, fmt.Sprintf("at most %d watches: remove an old one", maxDevices))
		return
	}
	p, err := s.Store.ApprovePairing(r.Context(), auth.NormalizePairCode(in.Code), u.ID, s.Now().Unix())
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no watch is waiting with that code (codes last 10 minutes)")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"platform": p.Platform, "name": p.Name})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such watch")
		return
	}
	if err := s.Store.DeleteDevice(r.Context(), u.ID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such watch")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
