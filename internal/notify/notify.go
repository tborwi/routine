// Package notify turns a routine block into a watch notification and delivers
// it: Web Push to the phone (which mirrors to any paired watch), ntfy,
// Pushover, Gotify and webhooks.
package notify

import (
	"fmt"
	"strconv"
	"time"
)

// Settings are a user's watch notification preferences.
type Settings struct {
	Intensity  int    `json:"intensity"`   // 0 (no vibration) .. 100
	DurationMs int    `json:"duration_ms"` // length of the buzz
	ShowName   bool   `json:"show_name"`   // show the block's name on the watch
	Clock      string `json:"clock"`       // "24" or "12"
}

// Limits for the settings sliders.
const (
	MinDurationMs = 100
	MaxDurationMs = 5000
)

// Event is one occurrence of a block (or a test).
type Event struct {
	BlockID     int64
	Kind        string // big | small | moment
	Title       string
	StartMin    int
	DurationMin int
	At          time.Time // the occurrence, in the user's time zone
	Test        bool
}

// Message is what every channel delivers. It is also the Web Push payload.
type Message struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	Tag     string `json:"tag"`
	Kind    string `json:"kind"`
	Vibrate []int  `json:"vibrate,omitempty"`
	Silent  bool   `json:"silent,omitempty"`
	TS      int64  `json:"ts"` // unix milliseconds of the occurrence
	URL     string `json:"url"`
	Test    bool   `json:"test,omitempty"`
}

// KindLabel names a block kind for people.
func KindLabel(kind string) string {
	switch kind {
	case "big":
		return "Appointment"
	case "small":
		return "Task"
	case "moment":
		return "Moment"
	}
	return "Routine"
}

// Build renders an event for the watch, honouring the user's settings.
func Build(ev Event, s Settings) Message {
	m := Message{
		Kind:    ev.Kind,
		Tag:     "routine-" + strconv.FormatInt(ev.BlockID, 10),
		Vibrate: Pattern(s.Intensity, s.DurationMs),
		Silent:  s.Intensity <= 0,
		TS:      ev.At.UnixMilli(),
		URL:     "/",
		Test:    ev.Test,
	}
	if ev.Test {
		m.Tag = "routine-test"
		if s.ShowName {
			m.Title, m.Body = "Test buzz", "This is how Routine feels on your watch."
		} else {
			m.Title, m.Body = "Routine", "Test"
		}
		return m
	}
	when := FormatClock(ev.StartMin, s.Clock)
	switch ev.Kind {
	case "big":
		when = FormatRange(ev.StartMin, ev.StartMin+ev.DurationMin, s.Clock)
	case "small":
		if ev.DurationMin > 0 {
			when += " · " + FormatDuration(ev.DurationMin)
		}
	}
	name := ev.Title
	if name == "" {
		name = KindLabel(ev.Kind)
	}
	if s.ShowName {
		m.Title, m.Body = name, when
	} else {
		m.Title, m.Body = KindLabel(ev.Kind), when
	}
	return m
}

// Pattern converts intensity and duration into a vibration pattern (on/off
// milliseconds) for devices that can only switch the motor on and off.
// Lower intensity pulses the motor so it never reaches full strength.
func Pattern(intensity, durationMs int) []int {
	if intensity <= 0 || durationMs <= 0 {
		return nil
	}
	if intensity >= 90 {
		return []int{durationMs}
	}
	period := 50
	if p := durationMs / 40; p > period {
		period = p // keep the pattern short for long buzzes
	}
	on := period * intensity / 100
	if on < 8 {
		on = 8
	}
	off := period - on
	if off < 1 {
		return []int{durationMs}
	}
	var out []int
	for t := 0; t < durationMs; t += period {
		if len(out) > 0 {
			out = append(out, off)
		}
		seg := on
		if t+seg > durationMs {
			seg = durationMs - t
		}
		out = append(out, seg)
	}
	return out
}

// FormatClock writes minutes after midnight as "07:30" or "7:30 AM".
func FormatClock(min int, clock string) string {
	min = ((min % 1440) + 1440) % 1440
	h, m := min/60, min%60
	if clock != "12" {
		return fmt.Sprintf("%02d:%02d", h, m)
	}
	return fmt.Sprintf("%d:%02d %s", hour12(h), m, meridiem(h))
}

// FormatRange writes "07:00–08:00" or "7:00–8:00 AM" / "11:30 AM–12:30 PM".
func FormatRange(from, to int, clock string) string {
	if clock != "12" {
		return FormatClock(from, clock) + "–" + FormatClock(to, clock)
	}
	fh, th := (from%1440)/60, (to%1440)/60
	if meridiem(fh) == meridiem(th) {
		return fmt.Sprintf("%d:%02d–%s", hour12(fh), from%60, FormatClock(to, clock))
	}
	return FormatClock(from, clock) + "–" + FormatClock(to, clock)
}

// FormatDuration writes "15 min", "1 h" or "1 h 30 min".
func FormatDuration(min int) string {
	switch {
	case min < 60:
		return fmt.Sprintf("%d min", min)
	case min%60 == 0:
		return fmt.Sprintf("%d h", min/60)
	}
	return fmt.Sprintf("%d h %d min", min/60, min%60)
}

func hour12(h int) int {
	if h%12 == 0 {
		return 12
	}
	return h % 12
}

func meridiem(h int) string {
	if h < 12 {
		return "AM"
	}
	return "PM"
}
