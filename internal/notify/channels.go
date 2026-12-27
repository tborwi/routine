package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Delivery is everything a channel needs to send one notification.
type Delivery struct {
	Msg      Message
	Event    Event
	Settings Settings
	BaseURL  string
	Version  string
}

// Field describes one setting of a channel, for the settings form.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
	URL         bool   `json:"url,omitempty"`
}

// ChannelType is a kind of delivery target.
type ChannelType struct {
	ID     string                                                                             `json:"id"`
	Label  string                                                                             `json:"label"`
	Help   string                                                                             `json:"help"`
	Fields []Field                                                                            `json:"fields"`
	Send   func(ctx context.Context, c *http.Client, cfg map[string]string, d Delivery) error `json:"-"`
}

// ChannelTypes are the delivery targets besides Web Push.
var ChannelTypes = map[string]ChannelType{
	"ntfy": {
		ID: "ntfy", Label: "ntfy",
		Help: "Free, self-hostable push app (Android, iPhone). Notifications mirror to your watch. Intensity sets the ntfy priority.",
		Fields: []Field{
			{Key: "url", Label: "Topic URL", Placeholder: "https://ntfy.sh/my-routine-topic", Required: true, URL: true},
			{Key: "token", Label: "Access token (optional)", Secret: true},
			{Key: "username", Label: "Username (optional)"},
			{Key: "password", Label: "Password (optional)", Secret: true},
		},
		Send: sendNtfy,
	},
	"pushover": {
		ID: "pushover", Label: "Pushover",
		Help: "Push service with apps for Apple Watch and Wear OS. Intensity sets the Pushover priority.",
		Fields: []Field{
			{Key: "user", Label: "User key", Required: true, Secret: true},
			{Key: "token", Label: "Application token", Required: true, Secret: true},
			{Key: "device", Label: "Device name (optional)"},
			{Key: "sound", Label: "Sound (optional, e.g. vibrate)"},
		},
		Send: sendPushover,
	},
	"gotify": {
		ID: "gotify", Label: "Gotify",
		Help: "Self-hosted push server with an Android app. Intensity sets the Gotify priority.",
		Fields: []Field{
			{Key: "url", Label: "Server URL", Placeholder: "https://gotify.example.com", Required: true, URL: true},
			{Key: "token", Label: "Application token", Required: true, Secret: true},
		},
		Send: sendGotify,
	},
	"webhook": {
		ID: "webhook", Label: "Webhook",
		Help: "POSTs JSON to any URL (Home Assistant, Node-RED, your own script) at every block. Signed with HMAC-SHA256 when a secret is set.",
		Fields: []Field{
			{Key: "url", Label: "URL", Placeholder: "https://example.com/hook", Required: true, URL: true},
			{Key: "secret", Label: "Signing secret (optional)", Secret: true},
		},
		Send: sendWebhook,
	},
}

// ChannelTypeList returns the channel types in a stable order.
func ChannelTypeList() []ChannelType {
	return []ChannelType{ChannelTypes["ntfy"], ChannelTypes["pushover"], ChannelTypes["gotify"], ChannelTypes["webhook"]}
}

const maskPrefix = "••••"

// ValidateConfig checks and cleans a channel's settings. Unknown keys are dropped.
func ValidateConfig(typ string, in map[string]string) (map[string]string, error) {
	ct, ok := ChannelTypes[typ]
	if !ok {
		return nil, fmt.Errorf("unknown channel type %q", typ)
	}
	out := map[string]string{}
	for _, f := range ct.Fields {
		v := strings.TrimSpace(in[f.Key])
		if len(v) > 500 {
			return nil, fmt.Errorf("%s is too long", f.Label)
		}
		if v == "" {
			if f.Required {
				return nil, fmt.Errorf("%s is required", f.Label)
			}
			continue
		}
		if f.URL {
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, fmt.Errorf("%s must be an http(s) URL", f.Label)
			}
			if typ == "ntfy" && strings.Trim(u.Path, "/") == "" {
				return nil, errors.New("Topic URL needs the topic, like https://ntfy.sh/my-topic")
			}
		}
		out[f.Key] = v
	}
	return out, nil
}

// MaskConfig hides secret values for display.
func MaskConfig(typ string, cfg map[string]string) map[string]string {
	out := map[string]string{}
	ct := ChannelTypes[typ]
	secret := map[string]bool{}
	for _, f := range ct.Fields {
		secret[f.Key] = f.Secret
	}
	for k, v := range cfg {
		if secret[k] && v != "" {
			if len(v) > 10 {
				v = maskPrefix + v[len(v)-4:]
			} else {
				v = maskPrefix
			}
		}
		out[k] = v
	}
	return out
}

// MergeConfig applies an edit: a secret left empty or still masked keeps its old value.
func MergeConfig(typ string, old, in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		out[k] = v
	}
	for _, f := range ChannelTypes[typ].Fields {
		if !f.Secret {
			continue
		}
		if v, ok := in[f.Key]; !ok || strings.HasPrefix(v, maskPrefix) {
			out[f.Key] = old[f.Key]
		}
	}
	return out
}

func post(ctx context.Context, c *http.Client, req *http.Request) error {
	req = req.WithContext(ctx)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 120 {
			msg = msg[:120] + "…"
		}
		if msg != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func jsonRequest(method, u string, v any, version string) (*http.Request, []byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequest(method, u, bytes.NewReader(b))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Routine/"+version)
	return req, b, nil
}

// NtfyPriority maps intensity to ntfy's 1..5 (2 = silent, 5 = long buzzes).
func NtfyPriority(intensity int) int {
	switch {
	case intensity <= 0:
		return 2
	case intensity < 40:
		return 3
	case intensity < 75:
		return 4
	}
	return 5
}

func sendNtfy(ctx context.Context, c *http.Client, cfg map[string]string, d Delivery) error {
	u, err := url.Parse(cfg["url"])
	if err != nil {
		return err
	}
	path := strings.Trim(u.Path, "/")
	i := strings.LastIndex(path, "/")
	topic, root := path[i+1:], ""
	if i >= 0 {
		root = "/" + path[:i]
	}
	u.Path, u.RawQuery = root+"/", ""
	req, _, err := jsonRequest(http.MethodPost, u.String(), map[string]any{
		"topic":    topic,
		"title":    d.Msg.Title,
		"message":  d.Msg.Body,
		"priority": NtfyPriority(d.Settings.Intensity),
		"click":    d.BaseURL + "/",
		"tags":     []string{"routine"},
	}, d.Version)
	if err != nil {
		return err
	}
	if t := cfg["token"]; t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	} else if cfg["username"] != "" {
		req.SetBasicAuth(cfg["username"], cfg["password"])
	}
	return post(ctx, c, req)
}

// PushoverPriority maps intensity to Pushover's -1 (quiet), 0 or 1 (high).
func PushoverPriority(intensity int) int {
	switch {
	case intensity <= 0:
		return -1
	case intensity < 75:
		return 0
	}
	return 1
}

// pushoverAPI is a variable so tests can point it at a fake server.
var pushoverAPI = "https://api.pushover.net/1/messages.json"

func sendPushover(ctx context.Context, c *http.Client, cfg map[string]string, d Delivery) error {
	form := url.Values{
		"token":     {cfg["token"]},
		"user":      {cfg["user"]},
		"title":     {d.Msg.Title},
		"message":   {d.Msg.Body},
		"priority":  {strconv.Itoa(PushoverPriority(d.Settings.Intensity))},
		"timestamp": {strconv.FormatInt(d.Msg.TS/1000, 10)},
		"url":       {d.BaseURL + "/"},
		"url_title": {"Open Routine"},
	}
	if v := cfg["device"]; v != "" {
		form.Set("device", v)
	}
	if v := cfg["sound"]; v != "" {
		form.Set("sound", v)
	}
	req, err := http.NewRequest(http.MethodPost, pushoverAPI, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Routine/"+d.Version)
	return post(ctx, c, req)
}

// GotifyPriority maps intensity to Gotify's scale (1 silent, 5 normal, 8 heads-up).
func GotifyPriority(intensity int) int {
	switch {
	case intensity <= 0:
		return 1
	case intensity < 75:
		return 5
	}
	return 8
}

func sendGotify(ctx context.Context, c *http.Client, cfg map[string]string, d Delivery) error {
	req, _, err := jsonRequest(http.MethodPost, strings.TrimRight(cfg["url"], "/")+"/message", map[string]any{
		"title":    d.Msg.Title,
		"message":  d.Msg.Body,
		"priority": GotifyPriority(d.Settings.Intensity),
		"extras": map[string]any{
			"client::notification": map[string]any{"click": map[string]string{"url": d.BaseURL + "/"}},
		},
	}, d.Version)
	if err != nil {
		return err
	}
	req.Header.Set("X-Gotify-Key", cfg["token"])
	return post(ctx, c, req)
}

// WebhookPayload is the JSON body of a webhook call (documented in docs/API.md).
type WebhookPayload struct {
	Event     string         `json:"event"` // block.start | test
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	ShowName  bool           `json:"show_name"`
	At        string         `json:"at"` // RFC 3339, user's time zone
	Block     *WebhookBlock  `json:"block,omitempty"`
	Vibration WebhookVibrate `json:"vibration"`
}

// WebhookBlock describes the block that started.
type WebhookBlock struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	StartMin    int    `json:"start_min"`
	DurationMin int    `json:"duration_min"`
}

// WebhookVibrate carries the user's vibration settings.
type WebhookVibrate struct {
	Intensity  int   `json:"intensity"`
	DurationMs int   `json:"duration_ms"`
	Pattern    []int `json:"pattern"`
}

func sendWebhook(ctx context.Context, c *http.Client, cfg map[string]string, d Delivery) error {
	p := WebhookPayload{
		Event: "block.start", Title: d.Msg.Title, Body: d.Msg.Body, ShowName: d.Settings.ShowName,
		At:        d.Event.At.Format(time.RFC3339),
		Vibration: WebhookVibrate{Intensity: d.Settings.Intensity, DurationMs: d.Settings.DurationMs, Pattern: d.Msg.Vibrate},
	}
	if p.Vibration.Pattern == nil {
		p.Vibration.Pattern = []int{}
	}
	if d.Event.Test {
		p.Event = "test"
	} else {
		p.Block = &WebhookBlock{ID: d.Event.BlockID, Kind: d.Event.Kind, Name: d.Event.Title,
			StartMin: d.Event.StartMin, DurationMin: d.Event.DurationMin}
	}
	req, body, err := jsonRequest(http.MethodPost, cfg["url"], p, d.Version)
	if err != nil {
		return err
	}
	req.Header.Set("X-Routine-Event", p.Event)
	if s := cfg["secret"]; s != "" {
		mac := hmac.New(sha256.New, []byte(s))
		mac.Write(body)
		req.Header.Set("X-Routine-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return post(ctx, c, req)
}
