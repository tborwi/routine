package sched

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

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
	return []notify.Result{{OK: true}}
}

func (f *fakeDeliver) take() []notify.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.got
	f.got = nil
	return g
}

func setup(t *testing.T, tz string) (*store.Store, *store.User, *Scheduler, *fakeDeliver) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u := &store.User{Name: "T", Timezone: tz, Clock: "24", VibeIntensity: 50, VibeDuration: 500, ShowName: true, CreatedAt: 1}
	if err := st.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	fd := &fakeDeliver{}
	s := &Scheduler{Store: st, Deliver: fd, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return st, u, s, fd
}

func addBlock(t *testing.T, st *store.Store, u *store.User, kind string, start, days int, updated int64) store.Block {
	t.Helper()
	b := store.Block{UserID: u.ID, Kind: kind, Title: kind, StartMin: start, DurationMin: 30, Days: days, Notify: true,
		CreatedAt: updated, UpdatedAt: updated}
	if err := st.CreateBlock(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func tick(s *Scheduler, now time.Time) int {
	n := s.Tick(context.Background(), now)
	s.Wait()
	return n
}

func TestTickFiresOnceInItsMinute(t *testing.T) {
	st, u, s, fd := setup(t, "America/Chicago")
	loc, _ := time.LoadLocation("America/Chicago")
	b := addBlock(t, st, u, "big", 7*60, 127, 0)

	if n := tick(s, time.Date(2026, 12, 28, 6, 59, 59, 0, loc)); n != 0 {
		t.Fatalf("fired early: %d", n)
	}
	if n := tick(s, time.Date(2026, 12, 28, 7, 0, 3, 0, loc)); n != 1 {
		t.Fatalf("did not fire at 07:00: %d", n)
	}
	ev := fd.take()
	if len(ev) != 1 || ev[0].BlockID != b.ID || !ev[0].At.Equal(time.Date(2026, 12, 28, 7, 0, 0, 0, loc)) {
		t.Fatalf("events %+v", ev)
	}
	for _, sec := range []int{10, 30, 59} { // later ticks in the same minute
		if n := tick(s, time.Date(2026, 12, 28, 7, 0, sec, 0, loc)); n != 0 {
			t.Fatalf("fired twice")
		}
	}
	if n := tick(s, time.Date(2026, 12, 28, 7, 1, 30, 0, loc)); n != 0 {
		t.Fatalf("fired again within grace")
	}
	if n := tick(s, time.Date(2026, 12, 29, 7, 0, 0, 0, loc)); n != 1 {
		t.Fatalf("did not fire the next day")
	}
}

func TestTickCatchesUpAfterRestartWithinGrace(t *testing.T) {
	st, u, s, _ := setup(t, "UTC")
	addBlock(t, st, u, "small", 8*60, 127, 0)
	if n := tick(s, time.Date(2026, 12, 28, 8, 2, 0, 0, time.UTC)); n != 1 {
		t.Fatalf("missed a block 2 minutes late: %d", n)
	}
	addBlock(t, st, u, "small", 9*60, 127, 0)
	if n := tick(s, time.Date(2026, 12, 28, 9, 3, 0, 0, time.UTC)); n != 0 {
		t.Fatalf("fired a block 3 minutes late (stale): %d", n)
	}
}

func TestTickAcrossMidnightAndDays(t *testing.T) {
	st, u, s, fd := setup(t, "Europe/Berlin")
	loc, _ := time.LoadLocation("Europe/Berlin")
	// Monday 2026-12-28. Bits: Sunday=1 ... Saturday=64.
	sundayOnly := addBlock(t, st, u, "moment", 23*60+59, 1, 0)
	mondayOnly := addBlock(t, st, u, "moment", 0, 2, 0)
	addBlock(t, st, u, "moment", 12*60, 1<<2, 0) // Tuesday noon: must not fire on Monday

	// 00:01 Monday: Sunday 23:59 (yesterday) and Monday 00:00 are both in the window
	if n := tick(s, time.Date(2026, 12, 28, 0, 1, 0, 0, loc)); n != 2 {
		t.Fatalf("fired %d, want 2", n)
	}
	ids := map[int64]bool{}
	for _, e := range fd.take() {
		ids[e.BlockID] = true
	}
	if !ids[sundayOnly.ID] || !ids[mondayOnly.ID] {
		t.Fatalf("fired %v", ids)
	}
	if n := tick(s, time.Date(2026, 12, 28, 12, 0, 0, 0, loc)); n != 0 {
		t.Fatalf("Tuesday block fired on Monday")
	}
}

func TestTickSkipsBlocksPlacedAfterTheirTime(t *testing.T) {
	st, u, s, _ := setup(t, "UTC")
	now := time.Date(2026, 12, 28, 10, 0, 20, 0, time.UTC)
	addBlock(t, st, u, "big", 10*60, 127, now.Unix()-5) // dropped onto 10:00 at 10:00:15
	if n := tick(s, now); n != 0 {
		t.Fatalf("block dropped onto the current minute fired: %d", n)
	}
	if n := tick(s, now.Add(24*time.Hour)); n != 1 {
		t.Fatalf("it should fire the next day: %d", n)
	}
}

func TestTickRespectsNotifyAndTimezones(t *testing.T) {
	st, u, s, _ := setup(t, "Asia/Tokyo")
	b := addBlock(t, st, u, "big", 9*60, 127, 0)
	b.Notify = false
	if err := st.UpdateBlock(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	if n := tick(s, time.Date(2026, 12, 28, 9, 0, 0, 0, tokyo)); n != 0 {
		t.Fatal("block with notifications off fired")
	}
	b.Notify = true
	st.UpdateBlock(context.Background(), &b)
	// 09:00 UTC is 18:00 in Tokyo: nothing
	if n := tick(s, time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)); n != 0 {
		t.Fatal("fired in the wrong time zone")
	}
	if n := tick(s, time.Date(2026, 12, 29, 9, 0, 0, 0, tokyo)); n != 1 {
		t.Fatal("did not fire at 09:00 Tokyo")
	}
}

func TestTickDST(t *testing.T) {
	st, u, s, _ := setup(t, "America/New_York")
	ny, _ := time.LoadLocation("America/New_York")
	addBlock(t, st, u, "moment", 90, 127, 0) // 01:30 happens twice on 2026-11-01
	first := time.Date(2026, 11, 1, 1, 30, 10, 0, ny)
	second := first.Add(time.Hour) // the repeated 01:30 (EST)
	if second.Hour() != 1 || second.Minute() != 30 {
		t.Skip("tz data does not have the 2026 fall-back")
	}
	if n := tick(s, first); n != 1 {
		t.Fatalf("first 01:30: %d", n)
	}
	if n := tick(s, second); n != 0 {
		t.Fatalf("fired again in the repeated hour")
	}
}

func TestUpcoming(t *testing.T) {
	loc, _ := time.LoadLocation("America/Chicago")
	blocks := []store.Block{
		{ID: 1, Kind: "big", StartMin: 6 * 60, Days: 127},
		{ID: 2, Kind: "small", StartMin: 22 * 60, Days: 0b0111110}, // weekdays
		{ID: 3, Kind: "moment", StartMin: 8 * 60, Days: 1},         // Sundays
	}
	from := time.Date(2026, 12, 25, 12, 0, 0, 0, loc) // Friday noon
	occ := Upcoming(blocks, loc, from, from.Add(48*time.Hour))
	var got []string
	for _, o := range occ {
		got = append(got, o.At.Format("Mon 15:04")+"#"+string(rune('0'+o.Block.ID)))
	}
	want := []string{"Fri 22:00#2", "Sat 06:00#1", "Sun 06:00#1", "Sun 08:00#3"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}
