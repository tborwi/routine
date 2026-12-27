// Package sched watches the clock and fires each block when it starts.
package sched

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/tborwi/routine/internal/notify"
	"github.com/tborwi/routine/internal/store"
)

// Deliverer sends one event to a user.
type Deliverer interface {
	Deliver(ctx context.Context, u *store.User, ev notify.Event, only string) []notify.Result
}

// Scheduler checks for starting blocks every few seconds. Each occurrence is
// recorded in the database before it is sent, so it fires exactly once even
// across restarts; occurrences missed by more than Grace are skipped.
type Scheduler struct {
	Store   *store.Store
	Deliver Deliverer
	Log     *slog.Logger
	Now     func() time.Time
	Every   time.Duration // how often to check (default 5 s)
	Grace   int           // minutes a late occurrence still fires (default 2)

	locs sync.Map // time zone name -> *time.Location
	wg   sync.WaitGroup
}

// Run checks until ctx ends, then waits for deliveries in flight.
func (s *Scheduler) Run(ctx context.Context) {
	every := s.Every
	if every <= 0 {
		every = 5 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	lastPrune := time.Time{}
	for {
		now := s.now()
		s.Tick(ctx, now)
		if now.Sub(lastPrune) > time.Hour {
			if err := s.Store.Prune(ctx, now.Unix()); err != nil && ctx.Err() == nil {
				s.Log.Error("prune", "err", err)
			}
			lastPrune = now
		}
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
		}
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Location loads a time zone, falling back to UTC.
func (s *Scheduler) Location(tz string) *time.Location {
	if l, ok := s.locs.Load(tz); ok {
		return l.(*time.Location)
	}
	l, err := time.LoadLocation(tz)
	if err != nil || tz == "" || tz == "Local" {
		l = time.UTC
	}
	s.locs.Store(tz, l)
	return l
}

type due struct {
	block store.Block
	at    time.Time
}

// Tick fires every block whose start is between now-Grace and now. It returns
// the number of occurrences it started sending.
func (s *Scheduler) Tick(ctx context.Context, now time.Time) int {
	grace := s.Grace
	if grace <= 0 {
		grace = 2
	}
	tzs, err := s.Store.Timezones(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("list time zones", "err", err)
		}
		return 0
	}
	byUser := map[int64][]due{}
	for _, tz := range tzs {
		loc := s.Location(tz)
		local := now.In(loc)
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		mod := local.Hour()*60 + local.Minute()
		type window struct {
			day      time.Time
			from, to int
		}
		wins := []window{{today, max(0, mod-grace), mod}}
		if mod-grace < 0 { // the window reaches back over midnight
			wins = append(wins, window{today.AddDate(0, 0, -1), 1440 + mod - grace, 1439})
		}
		for _, w := range wins {
			blocks, err := s.Store.DueBlocks(ctx, tz, w.from, w.to, 1<<int(w.day.Weekday()))
			if err != nil {
				s.Log.Error("due blocks", "tz", tz, "err", err)
				continue
			}
			for _, b := range blocks {
				at := time.Date(w.day.Year(), w.day.Month(), w.day.Day(), b.StartMin/60, b.StartMin%60, 0, 0, loc)
				if at.After(now) {
					continue
				}
				fresh, err := s.Store.MarkFired(ctx, b.ID, w.day.Format("2006-01-02"), b.StartMin, now.Unix())
				if err != nil {
					s.Log.Error("mark fired", "block", b.ID, "err", err)
					continue
				}
				// A block placed on (or moved to) a time that had already come
				// is recorded but not sent: it fires from the next day on.
				if !fresh || b.UpdatedAt > at.Unix() {
					continue
				}
				byUser[b.UserID] = append(byUser[b.UserID], due{b, at})
			}
		}
	}
	n := 0
	for uid, list := range byUser {
		u, err := s.Store.GetUser(ctx, uid)
		if err != nil {
			s.Log.Error("load user", "user", uid, "err", err)
			continue
		}
		for _, d := range list {
			n++
			ev := notify.Event{BlockID: d.block.ID, Kind: d.block.Kind, Title: d.block.Title,
				StartMin: d.block.StartMin, DurationMin: d.block.DurationMin, At: d.at}
			s.wg.Add(1)
			go func(u *store.User, ev notify.Event) {
				defer s.wg.Done()
				dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
				defer cancel()
				res := s.Deliver.Deliver(dctx, u, ev, "")
				ok := 0
				for _, r := range res {
					if r.OK {
						ok++
					}
				}
				s.Log.Info("block started", "user", u.ID, "block", ev.BlockID, "kind", ev.Kind,
					"delivered", ok, "targets", len(res))
			}(u, ev)
		}
	}
	return n
}

// Wait blocks until deliveries started by Tick have finished (for tests).
func (s *Scheduler) Wait() { s.wg.Wait() }

// Occurrence is one upcoming start of a block.
type Occurrence struct {
	Block store.Block
	At    time.Time
}

// Upcoming lists the starts of blocks between from and to in loc, in order.
func Upcoming(blocks []store.Block, loc *time.Location, from, to time.Time) []Occurrence {
	var out []Occurrence
	start := from.In(loc)
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	for d := day; !d.After(to); d = d.AddDate(0, 0, 1) {
		bit := 1 << int(d.Weekday())
		for _, b := range blocks {
			if b.Days&bit == 0 {
				continue
			}
			at := time.Date(d.Year(), d.Month(), d.Day(), b.StartMin/60, b.StartMin%60, 0, 0, loc)
			if !at.Before(from) && at.Before(to) {
				out = append(out, Occurrence{b, at})
			}
		}
	}
	// blocks are sorted by start within a day and days are walked in order,
	// but DST can reorder; keep it exact.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].At.Before(out[j-1].At); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
