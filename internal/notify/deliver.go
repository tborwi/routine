package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/tborwi/routine/internal/store"
)

// SettingsOf reads a user's notification settings.
func SettingsOf(u *store.User) Settings {
	return Settings{Intensity: u.VibeIntensity, DurationMs: u.VibeDuration, ShowName: u.ShowName, Clock: u.Clock}
}

var errBlocked = errors.New("address not allowed (ROUTINE_OUTBOUND_PUBLIC_ONLY)")

// NewHTTPClient returns the client used for every outbound delivery. With
// publicOnly it refuses to connect to loopback, private and link-local
// addresses, which matters on servers open to strangers.
func NewHTTPClient(publicOnly bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if publicOnly {
		d.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !PublicIP(ip) {
				return errBlocked
			}
			return nil
		}
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         d.DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        64,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		return nil
	}}
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// PublicIP reports whether ip is a normal Internet address.
func PublicIP(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip))
}

// ---------------------------------------------------------------- Web Push

// WebPush sends encrypted Web Push messages signed with the server's VAPID key.
type WebPush struct {
	Public, Private, Subject string
	Client                   *http.Client
}

// GenerateVAPID makes a new VAPID key pair.
func GenerateVAPID() (private, public string, err error) { return webpush.GenerateVAPIDKeys() }

// Send delivers m to one subscription. gone is true when the push service
// says the subscription no longer exists (it should then be deleted).
func (w *WebPush) Send(ctx context.Context, sub store.PushSub, m Message) (gone bool, err error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{Auth: sub.Auth, P256dh: sub.P256dh},
	}, &webpush.Options{
		HTTPClient: w.Client,
		// webpush-go adds "mailto:" itself unless the subject is an https URL
		Subscriber:      strings.TrimPrefix(w.Subject, "mailto:"),
		VAPIDPublicKey:  w.Public,
		VAPIDPrivateKey: w.Private,
		TTL:             600, // a reminder that arrives 10 minutes late is noise
		Urgency:         webpush.UrgencyHigh,
		Topic:           m.Tag,
	})
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return true, fmt.Errorf("subscription expired (HTTP %d)", resp.StatusCode)
	case resp.StatusCode >= 400:
		return false, fmt.Errorf("push service answered HTTP %d", resp.StatusCode)
	}
	return false, nil
}

// ---------------------------------------------------------------- dispatcher

// Result is the outcome of one delivery attempt.
type Result struct {
	Target string `json:"target"` // "push:3", "channel:2"
	Type   string `json:"type"`
	Label  string `json:"label"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// Dispatcher fans an event out to every delivery target of a user.
type Dispatcher struct {
	Store   *store.Store
	Push    *WebPush
	Client  *http.Client
	BaseURL string
	Version string
	Log     *slog.Logger
}

// Deliver sends ev to the user's phones and channels. only limits it to one
// target ("push:<id>" or "channel:<id>"); a disabled channel is only used when
// named in only (so it can be tested before it is switched on).
func (d *Dispatcher) Deliver(ctx context.Context, u *store.User, ev Event, only string) []Result {
	s := SettingsOf(u)
	m := Build(ev, s)
	subs, err := d.Store.ListPushSubs(ctx, u.ID)
	if err != nil {
		d.Log.Error("list push subscriptions", "user", u.ID, "err", err)
	}
	chans, err := d.Store.ListChannels(ctx, u.ID)
	if err != nil {
		d.Log.Error("list channels", "user", u.ID, "err", err)
	}

	type outcome struct {
		Result
		id   int64
		gone string // push endpoint to delete
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out []outcome
	)
	add := func(o outcome) { mu.Lock(); out = append(out, o); mu.Unlock() }

	for _, sub := range subs {
		target := "push:" + strconv.FormatInt(sub.ID, 10)
		if only != "" && only != target {
			continue
		}
		wg.Add(1)
		go func(sub store.PushSub) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			o := outcome{Result: Result{Target: target, Type: "push", Label: sub.Label}, id: sub.ID}
			gone, err := d.Push.Send(cctx, sub, m)
			if err != nil {
				o.Error = shortErr(err)
				if gone {
					o.gone = sub.Endpoint
				}
			} else {
				o.OK = true
			}
			add(o)
		}(sub)
	}
	dl := Delivery{Msg: m, Event: ev, Settings: s, BaseURL: d.BaseURL, Version: d.Version}
	for _, c := range chans {
		target := "channel:" + strconv.FormatInt(c.ID, 10)
		if only != "" && only != target || only == "" && !c.Enabled {
			continue
		}
		ct, ok := ChannelTypes[c.Type]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(c store.Channel) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			label := c.Label
			if label == "" {
				label = ct.Label
			}
			o := outcome{Result: Result{Target: target, Type: c.Type, Label: label}, id: c.ID}
			if err := ct.Send(cctx, d.Client, c.Config, dl); err != nil {
				o.Error = shortErr(err)
			} else {
				o.OK = true
			}
			add(o)
		}(c)
	}
	wg.Wait()

	now := time.Now().Unix()
	results := make([]Result, 0, len(out))
	for _, o := range out {
		switch {
		case o.gone != "":
			_ = d.Store.DeletePushEndpoint(ctx, o.gone)
		case o.Type == "push":
			_ = d.Store.PushResult(ctx, o.id, now, o.Error)
		default:
			_ = d.Store.ChannelResult(ctx, o.id, now, o.Error)
		}
		if o.Error != "" {
			d.Log.Warn("delivery failed", "user", u.ID, "target", o.Target, "err", o.Error)
		}
		results = append(results, o.Result)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Target < results[j].Target })
	return results
}

func shortErr(err error) string {
	s := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		s = "timed out"
	}
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
