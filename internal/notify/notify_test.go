package notify

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"github.com/tborwi/routine/internal/store"
)

var at = time.Date(2026, 12, 28, 7, 30, 0, 0, time.UTC)

func TestBuild(t *testing.T) {
	cases := []struct {
		ev          Event
		s           Settings
		title, body string
	}{
		{Event{Kind: "big", Title: "Gym", StartMin: 360, DurationMin: 60, At: at}, Settings{ShowName: true, Clock: "24"}, "Gym", "06:00–07:00"},
		{Event{Kind: "big", Title: "Gym", StartMin: 690, DurationMin: 60, At: at}, Settings{ShowName: true, Clock: "12"}, "Gym", "11:30 AM–12:30 PM"},
		{Event{Kind: "big", Title: "Gym", StartMin: 420, DurationMin: 90, At: at}, Settings{ShowName: true, Clock: "12"}, "Gym", "7:00–8:30 AM"},
		{Event{Kind: "small", Title: "Meds", StartMin: 450, DurationMin: 15, At: at}, Settings{ShowName: true, Clock: "24"}, "Meds", "07:30 · 15 min"},
		{Event{Kind: "moment", Title: "Leave", StartMin: 465, At: at}, Settings{ShowName: true, Clock: "12"}, "Leave", "7:45 AM"},
		{Event{Kind: "moment", Title: "Secret thing", StartMin: 465, At: at}, Settings{ShowName: false, Clock: "24"}, "Moment", "07:45"},
		{Event{Kind: "big", Title: "Therapy", StartMin: 900, DurationMin: 50, At: at}, Settings{ShowName: false, Clock: "24"}, "Appointment", "15:00–15:50"},
		{Event{Kind: "small", Title: "", StartMin: 0, DurationMin: 90, At: at}, Settings{ShowName: true, Clock: "24"}, "Task", "00:00 · 1 h 30 min"},
		{Event{Kind: "test", Test: true, At: at}, Settings{ShowName: true}, "Test buzz", "This is how Routine feels on your watch."},
		{Event{Kind: "test", Test: true, At: at}, Settings{ShowName: false}, "Routine", "Test"},
	}
	for _, c := range cases {
		m := Build(c.ev, c.s)
		if m.Title != c.title || m.Body != c.body {
			t.Errorf("Build(%+v, %+v) = %q / %q, want %q / %q", c.ev, c.s, m.Title, m.Body, c.title, c.body)
		}
		if strings.Contains(m.Title+m.Body, "Secret") || strings.Contains(m.Title+m.Body, "Therapy") {
			t.Errorf("name leaked with ShowName off: %+v", m)
		}
	}
}

func TestPattern(t *testing.T) {
	if p := Pattern(0, 800); p != nil {
		t.Errorf("intensity 0 should not vibrate, got %v", p)
	}
	if p := Pattern(100, 800); !reflect.DeepEqual(p, []int{800}) {
		t.Errorf("full intensity = one long buzz, got %v", p)
	}
	for _, in := range []int{1, 10, 30, 50, 70, 89} {
		for _, d := range []int{100, 600, 1000, 5000} {
			p := Pattern(in, d)
			total, on := 0, 0
			for i, v := range p {
				if v <= 0 {
					t.Fatalf("Pattern(%d,%d) has non-positive segment: %v", in, d, p)
				}
				total += v
				if i%2 == 0 {
					on += v
				}
			}
			if len(p)%2 != 1 {
				t.Errorf("Pattern(%d,%d) must end with a vibration: %v", in, d, p)
			}
			// ends on a buzz, so it may stop up to one pulse period early
			if total < d-d/40-50 || total > d {
				t.Errorf("Pattern(%d,%d) lasts %d ms", in, d, total)
			}
			if len(p) > 100 {
				t.Errorf("Pattern(%d,%d) too long: %d segments", in, d, len(p))
			}
			if in < 50 && on > total*7/10 {
				t.Errorf("Pattern(%d,%d) too strong: %d of %d ms on", in, d, on, total)
			}
		}
	}
	// a stronger setting never vibrates less
	if on(Pattern(30, 1000)) >= on(Pattern(70, 1000)) {
		t.Error("70% should vibrate more than 30%")
	}
}

func on(p []int) (n int) {
	for i := 0; i < len(p); i += 2 {
		n += p[i]
	}
	return
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		min   int
		clock string
		want  string
	}{{0, "24", "00:00"}, {0, "12", "12:00 AM"}, {720, "12", "12:00 PM"}, {1439, "24", "23:59"}, {1439, "12", "11:59 PM"}, {1440, "24", "00:00"}} {
		if got := FormatClock(c.min, c.clock); got != c.want {
			t.Errorf("FormatClock(%d,%s) = %q, want %q", c.min, c.clock, got, c.want)
		}
	}
	if got := FormatRange(1380, 1440, "24"); got != "23:00–00:00" {
		t.Errorf("range to midnight = %q", got)
	}
	if got := FormatDuration(60); got != "1 h" {
		t.Errorf("FormatDuration(60) = %q", got)
	}
}

func TestPriorities(t *testing.T) {
	for _, c := range []struct{ in, ntfy, po, go_ int }{{0, 2, -1, 1}, {20, 3, 0, 5}, {50, 4, 0, 5}, {80, 5, 1, 8}, {100, 5, 1, 8}} {
		if NtfyPriority(c.in) != c.ntfy || PushoverPriority(c.in) != c.po || GotifyPriority(c.in) != c.go_ {
			t.Errorf("intensity %d: ntfy %d pushover %d gotify %d", c.in, NtfyPriority(c.in), PushoverPriority(c.in), GotifyPriority(c.in))
		}
	}
}

func TestValidateMaskMerge(t *testing.T) {
	if _, err := ValidateConfig("ntfy", map[string]string{"url": "https://ntfy.sh/"}); err == nil {
		t.Error("ntfy URL without topic accepted")
	}
	if _, err := ValidateConfig("webhook", map[string]string{"url": "ftp://x"}); err == nil {
		t.Error("ftp webhook accepted")
	}
	if _, err := ValidateConfig("nope", nil); err == nil {
		t.Error("unknown type accepted")
	}
	cfg, err := ValidateConfig("pushover", map[string]string{"user": " uQiRzpo4DXghDmr9QzzfQu27cmVRsG ", "token": "azGDORePK8gMaC0QOYAMyEEuzJnyUi", "junk": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg["user"] != "uQiRzpo4DXghDmr9QzzfQu27cmVRsG" || cfg["junk"] != "" {
		t.Errorf("clean config = %v", cfg)
	}
	masked := MaskConfig("pushover", cfg)
	if masked["token"] != "••••nyUi" || strings.Contains(masked["user"], "uQiR") {
		t.Errorf("masked = %v", masked)
	}
	merged := MergeConfig("pushover", cfg, map[string]string{"user": masked["user"], "token": "newtoken0000000000000000000000", "device": "watch"})
	if merged["user"] != cfg["user"] || merged["token"] != "newtoken0000000000000000000000" || merged["device"] != "watch" {
		t.Errorf("merged = %v", merged)
	}
}

type captured struct {
	mu   sync.Mutex
	reqs []*http.Request
	body [][]byte
}

func (c *captured) handler(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.reqs = append(c.reqs, r)
		c.body = append(c.body, b)
		c.mu.Unlock()
		w.WriteHeader(status)
	}
}

func testDelivery() Delivery {
	ev := Event{BlockID: 7, Kind: "small", Title: "Meds", StartMin: 450, DurationMin: 15, At: at}
	s := Settings{Intensity: 80, DurationMs: 600, ShowName: true, Clock: "24"}
	return Delivery{Msg: Build(ev, s), Event: ev, Settings: s, BaseURL: "https://routine.example", Version: "test"}
}

func TestChannelsSend(t *testing.T) {
	var c captured
	srv := httptest.NewServer(c.handler(200))
	defer srv.Close()
	ctx := context.Background()
	d := testDelivery()

	if err := ChannelTypes["ntfy"].Send(ctx, srv.Client(), map[string]string{"url": srv.URL + "/sub/my-topic", "token": "tk_abc"}, d); err != nil {
		t.Fatal(err)
	}
	var nt map[string]any
	json.Unmarshal(c.body[0], &nt)
	if c.reqs[0].URL.Path != "/sub/" || nt["topic"] != "my-topic" || nt["title"] != "Meds" || nt["priority"] != float64(5) ||
		c.reqs[0].Header.Get("Authorization") != "Bearer tk_abc" {
		t.Errorf("ntfy request %s %v %v", c.reqs[0].URL.Path, nt, c.reqs[0].Header)
	}

	if err := ChannelTypes["gotify"].Send(ctx, srv.Client(), map[string]string{"url": srv.URL + "/", "token": "AbC"}, d); err != nil {
		t.Fatal(err)
	}
	if c.reqs[1].URL.Path != "/message" || c.reqs[1].Header.Get("X-Gotify-Key") != "AbC" {
		t.Errorf("gotify request %s %v", c.reqs[1].URL.Path, c.reqs[1].Header)
	}

	if err := ChannelTypes["webhook"].Send(ctx, srv.Client(), map[string]string{"url": srv.URL + "/hook", "secret": "s3cret"}, d); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(c.body[2])
	if c.reqs[2].Header.Get("X-Routine-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Error("bad webhook signature")
	}
	var wh WebhookPayload
	json.Unmarshal(c.body[2], &wh)
	if wh.Event != "block.start" || wh.Block == nil || wh.Block.Name != "Meds" || wh.Vibration.Intensity != 80 || len(wh.Vibration.Pattern) == 0 {
		t.Errorf("webhook payload %+v", wh)
	}

	old := pushoverAPI
	pushoverAPI = srv.URL + "/1/messages.json"
	defer func() { pushoverAPI = old }()
	if err := ChannelTypes["pushover"].Send(ctx, srv.Client(), map[string]string{"user": "u", "token": "t"}, d); err != nil {
		t.Fatal(err)
	}
	form, _ := url.ParseQuery(string(c.body[3]))
	if form.Get("priority") != "1" || form.Get("title") != "Meds" || form.Get("user") != "u" {
		t.Errorf("pushover form %v", form)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "topic is reserved", 403)
	}))
	defer bad.Close()
	err := ChannelTypes["ntfy"].Send(ctx, bad.Client(), map[string]string{"url": bad.URL + "/t"}, d)
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("error = %v", err)
	}
}

func TestPublicOnlyClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, err := NewHTTPClient(true).Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("loopback allowed with public-only client: %v", err)
	}
	if _, err := NewHTTPClient(false).Get(srv.URL); err != nil {
		t.Errorf("normal client: %v", err)
	}
}

// ---------------------------------------------------------------- Web Push, end to end

// browserKeys is the subscriber side of RFC 8291: a P-256 key and an auth secret.
type browserKeys struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func (b browserKeys) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(b.priv.PublicKey().Bytes())
}

// decrypt undoes RFC 8291 / RFC 8188 (aes128gcm) like a browser does.
func (b browserKeys) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	if rs < 18 || idlen != 65 {
		t.Fatalf("bad header rs=%d idlen=%d", rs, idlen)
	}
	pub, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := b.priv.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	info := append(append([]byte("WebPush: info\x00"), b.priv.PublicKey().Bytes()...), asPub...)
	ikm := make([]byte, 32)
	io.ReadFull(hkdf.New(sha256.New, shared, b.auth, info), ikm)
	cek, nonce := make([]byte, 16), make([]byte, 12)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	end := len(pt) - 1
	for end >= 0 && pt[end] == 0 {
		end--
	}
	if end < 0 || pt[end] != 2 {
		t.Fatalf("missing last-record delimiter")
	}
	return pt[:end]
}

// checkVAPID verifies the Authorization header like a push service does.
func checkVAPID(t *testing.T, h, audience, subject string) {
	t.Helper()
	if !strings.HasPrefix(h, "vapid ") {
		t.Fatalf("Authorization = %q", h)
	}
	parts := map[string]string{}
	for _, p := range strings.Split(strings.TrimPrefix(h, "vapid "), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		parts[k] = v
	}
	kb, err := base64.RawURLEncoding.DecodeString(parts["k"])
	if err != nil || len(kb) != 65 {
		t.Fatalf("bad k")
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), kb)
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
	seg := strings.Split(parts["t"], ".")
	if len(seg) != 3 {
		t.Fatalf("bad JWT")
	}
	sig, _ := base64.RawURLEncoding.DecodeString(seg[2])
	digest := sha256.Sum256([]byte(seg[0] + "." + seg[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("VAPID JWT signature does not verify")
	}
	var claims struct {
		Aud string `json:"aud"`
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	cb, _ := base64.RawURLEncoding.DecodeString(seg[1])
	json.Unmarshal(cb, &claims)
	if claims.Aud != audience || claims.Sub != subject || claims.Exp < time.Now().Unix() || claims.Exp > time.Now().Add(24*time.Hour).Unix() {
		t.Fatalf("claims %+v", claims)
	}
}

func TestWebPushAndDispatcher(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	u := &store.User{Name: "A", Timezone: "UTC", Clock: "24", VibeIntensity: 40, VibeDuration: 700, ShowName: false, CreatedAt: 1}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}

	priv, pub, err := GenerateVAPID()
	if err != nil {
		t.Fatal(err)
	}
	bk, _ := ecdh.P256().GenerateKey(rand.Reader)
	browser := browserKeys{priv: bk, auth: make([]byte, 16)}
	rand.Read(browser.auth)

	var mu sync.Mutex
	var got []byte
	var hdr http.Header
	push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/gone") {
			w.WriteHeader(410)
			return
		}
		got, hdr = b, r.Header.Clone()
		w.WriteHeader(201)
	}))
	defer push.Close()
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer hook.Close()

	authB64 := base64.RawURLEncoding.EncodeToString(browser.auth)
	live := &store.PushSub{UserID: u.ID, Endpoint: push.URL + "/push/abc", P256dh: browser.p256dh(), Auth: authB64, Label: "phone", CreatedAt: 1}
	dead := &store.PushSub{UserID: u.ID, Endpoint: push.URL + "/push/gone", P256dh: browser.p256dh(), Auth: authB64, Label: "old", CreatedAt: 1}
	st.SavePushSub(ctx, live)
	st.SavePushSub(ctx, dead)
	ch := &store.Channel{UserID: u.ID, Type: "webhook", Config: map[string]string{"url": hook.URL}, Enabled: true, CreatedAt: 1}
	st.CreateChannel(ctx, ch)
	off := &store.Channel{UserID: u.ID, Type: "webhook", Config: map[string]string{"url": hook.URL}, Enabled: false, CreatedAt: 1}
	st.CreateChannel(ctx, off)

	d := &Dispatcher{Store: st, Client: http.DefaultClient, BaseURL: "https://routine.example", Version: "t",
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Push: &WebPush{Public: pub, Private: priv, Subject: "mailto:routine@example.com", Client: http.DefaultClient}}
	ev := Event{BlockID: 9, Kind: "big", Title: "Dentist", StartMin: 600, DurationMin: 30, At: at}
	res := d.Deliver(ctx, u, ev, "")
	if len(res) != 3 {
		t.Fatalf("results %+v", res)
	}
	byTarget := map[string]Result{}
	for _, r := range res {
		byTarget[r.Type+":"+r.Label] = r
	}
	if !byTarget["push:phone"].OK || byTarget["push:old"].OK || byTarget["webhook:Webhook"].OK {
		t.Errorf("results %+v", res)
	}

	mu.Lock()
	payload := browser.decrypt(t, got)
	h := hdr
	mu.Unlock()
	checkVAPID(t, h.Get("Authorization"), push.URL, "mailto:routine@example.com")
	if h.Get("Content-Encoding") != "aes128gcm" || h.Get("Urgency") != "high" || h.Get("TTL") != "600" || h.Get("Topic") != "routine-9" {
		t.Errorf("push headers %v", h)
	}
	var m Message
	if err := json.Unmarshal(payload, &m); err != nil {
		t.Fatalf("payload %q: %v", payload, err)
	}
	if m.Title != "Appointment" || m.Body != "10:00–10:30" || strings.Contains(string(payload), "Dentist") || len(m.Vibrate) < 3 {
		t.Errorf("message %+v (name must be hidden, pattern pulsed)", m)
	}

	subs, _ := st.ListPushSubs(ctx, u.ID)
	if len(subs) != 1 || subs[0].Label != "phone" || subs[0].LastOKAt == 0 {
		t.Errorf("gone subscription not removed or ok not recorded: %+v", subs)
	}
	chans, _ := st.ListChannels(ctx, u.ID)
	if !strings.Contains(chans[0].LastError, "500") {
		t.Errorf("channel error not recorded: %+v", chans[0])
	}

	// only= sends to one (even disabled) target
	res = d.Deliver(ctx, u, Event{Kind: "test", Test: true, At: at}, "channel:"+itoa(off.ID))
	if len(res) != 1 || res[0].Target != "channel:"+itoa(off.ID) {
		t.Errorf("only= results %+v", res)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
