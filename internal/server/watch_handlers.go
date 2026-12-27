package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tborwi/routine/internal/auth"
	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/sched"
	"github.com/tborwi/routine/internal/store"
)

const pairTTL = 10 * time.Minute

var watchPlatforms = map[string]bool{
	"wearos": true, "watchos": true, "garmin": true, "zepp": true, "pebble": true, "fitbit": true,
	"tizen": true, "harmonyos": true, "other": true,
}

// handleStartPair is called by a watch app: it gets a code to show and a
// secret to poll with. The code is typed into the phone app to approve.
func (s *Server) handleStartPair(w http.ResponseWriter, r *http.Request) {
	if !s.pairLimit.allow("start:" + s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many pairing attempts: wait a few minutes")
		return
	}
	var in struct {
		Platform string `json:"platform"`
		Name     string `json:"name"`
	}
	if !readJSON(w, r, &in, 2<<10) {
		return
	}
	platform := strings.ToLower(strings.TrimSpace(in.Platform))
	if !watchPlatforms[platform] {
		platform = "other"
	}
	name := clip(in.Name, 60)
	if name == "" {
		name = "Watch"
	}
	poll := auth.NewToken()
	now := s.Now()
	var code string
	for try := 0; ; try++ {
		code = auth.NewPairCode()
		err := s.Store.CreatePairing(r.Context(), &store.Pairing{Code: code, PollHash: auth.HashToken(poll),
			Platform: platform, Name: name, CreatedAt: now.Unix(), ExpiresAt: now.Add(pairTTL).Unix()})
		if err == nil {
			break
		}
		if !errors.Is(err, store.ErrConflict) || try > 5 {
			s.internal(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code":       code[:3] + "-" + code[3:],
		"poll":       poll,
		"expires_in": int(pairTTL.Seconds()),
		"interval":   3,
		"pair_url":   s.Config.URL("/#pair=" + code),
	})
}

// handlePollPair tells a watch whether its code was approved; once it is, it
// hands over the device token exactly once.
func (s *Server) handlePollPair(w http.ResponseWriter, r *http.Request) {
	if !s.pollLimit.allow("poll:" + s.clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "polling too fast")
		return
	}
	var in struct {
		Poll string `json:"poll"`
	}
	if !readJSON(w, r, &in, 1<<10) {
		return
	}
	now := s.Now().Unix()
	p, err := s.Store.PairingByPoll(r.Context(), auth.HashToken(in.Poll), now)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusGone, map[string]string{"status": "expired", "error": "pairing expired: start again"})
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	if p.UserID == 0 {
		writeJSON(w, http.StatusOK, map[string]string{"status": "pending"})
		return
	}
	tok := auth.NewToken()
	d, err := s.Store.FinishPairing(r.Context(), p, auth.HashToken(tok), now)
	if err != nil {
		s.internal(w, err)
		return
	}
	u, err := s.Store.GetUser(r.Context(), d.UserID)
	if err != nil {
		s.internal(w, err)
		return
	}
	s.Log.Info("watch paired", "user", u.ID, "device", d.ID, "platform", d.Platform)
	writeJSON(w, http.StatusOK, map[string]any{"status": "approved", "token": tok, "device_id": d.ID, "name": u.Name})
}

// WatchBlock is a block as watch apps see it.
type WatchBlock struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"` // the kind's name when names are hidden
	StartMin    int    `json:"start_min"`
	DurationMin int    `json:"duration_min"`
	Days        int    `json:"days"`
	Notify      bool   `json:"notify"`
}

// WatchEvent is one upcoming occurrence, already rendered.
type WatchEvent struct {
	BlockID int64  `json:"block_id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	At      int64  `json:"at"`  // unix seconds
	End     int64  `json:"end"` // unix seconds (= at for moments)
}

// WatchSchedule is the answer of GET /api/watch/schedule (docs/API.md).
type WatchSchedule struct {
	V          int               `json:"v"`
	Rev        int64             `json:"rev"`
	Name       string            `json:"name"`
	Timezone   string            `json:"timezone"`
	Clock      string            `json:"clock"`
	Settings   notify.Settings   `json:"settings"`
	Pattern    []int             `json:"pattern"`
	Blocks     []WatchBlock      `json:"blocks"`
	Events     []WatchEvent      `json:"events"`
	ServerTime int64             `json:"server_time"`
	Device     map[string]string `json:"device"`
}

func (s *Server) handleWatchSchedule(w http.ResponseWriter, r *http.Request, d *store.Device, u *store.User) {
	hours := 36
	if h, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil {
		hours = clampInt(h, 1, 168)
	}
	blocks, err := s.Store.ListBlocks(r.Context(), u.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	set := notify.SettingsOf(u)
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := s.Now()
	out := WatchSchedule{V: 1, Rev: u.Rev, Name: u.Name, Timezone: u.Timezone, Clock: u.Clock, Settings: set,
		Pattern: notify.Pattern(set.Intensity, set.DurationMs), Blocks: []WatchBlock{}, Events: []WatchEvent{},
		ServerTime: now.Unix(), Device: map[string]string{"id": strconv.FormatInt(d.ID, 10), "name": d.Name}}
	if out.Pattern == nil {
		out.Pattern = []int{}
	}
	notifying := blocks[:0:0]
	for _, b := range blocks {
		if b.Notify {
			notifying = append(notifying, b)
		}
		title := b.Title
		if !set.ShowName {
			title = notify.KindLabel(b.Kind)
		}
		out.Blocks = append(out.Blocks, WatchBlock{ID: b.ID, Kind: b.Kind, Title: title, StartMin: b.StartMin,
			DurationMin: b.DurationMin, Days: b.Days, Notify: b.Notify})
	}
	for _, o := range sched.Upcoming(notifying, loc, now, now.Add(time.Duration(hours)*time.Hour)) {
		m := notify.Build(notify.Event{BlockID: o.Block.ID, Kind: o.Block.Kind, Title: o.Block.Title,
			StartMin: o.Block.StartMin, DurationMin: o.Block.DurationMin, At: o.At}, set)
		out.Events = append(out.Events, WatchEvent{BlockID: o.Block.ID, Kind: o.Block.Kind, Title: m.Title, Body: m.Body,
			At: o.At.Unix(), End: o.At.Add(time.Duration(o.Block.DurationMin) * time.Minute).Unix()})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleWatchUnpair lets a watch remove itself (its Unpair button).
func (s *Server) handleWatchUnpair(w http.ResponseWriter, r *http.Request, d *store.Device, u *store.User) {
	if err := s.Store.DeleteDevice(r.Context(), u.ID, d.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
