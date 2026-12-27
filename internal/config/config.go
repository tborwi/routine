// Package config reads Routine's settings from environment variables.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// Config holds every server-wide setting. Identity provider settings are read
// separately by the auth package through Getenv.
type Config struct {
	Addr          string
	BaseURL       *url.URL
	DataDir       string
	Signup        string   // open | allowlist | closed
	AllowedEmails []string // lower case; "@example.com" allows a whole domain
	LocalLogin    bool
	TrustProxy    bool
	PublicOnly    bool // refuse outbound requests (webhooks, ntfy, ...) to private addresses
	VAPIDSubject  string
	Getenv        func(string) string
}

// Load builds a Config from getenv (os.Getenv when nil).
func Load(getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	c := &Config{Getenv: getenv}
	c.Addr = def(getenv("ROUTINE_ADDR"), ":8080")

	raw := def(getenv("ROUTINE_BASE_URL"), "http://localhost:8080")
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("ROUTINE_BASE_URL must look like https://routine.example.com (got %q)", raw)
	}
	if u.Path != "" || u.RawQuery != "" {
		return nil, fmt.Errorf("ROUTINE_BASE_URL must be the root of a (sub)domain, without a path (got %q)", raw)
	}
	c.BaseURL = u

	c.DataDir = def(getenv("ROUTINE_DATA_DIR"), "./data")

	for _, e := range strings.Split(getenv("ROUTINE_ALLOWED_EMAILS"), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			c.AllowedEmails = append(c.AllowedEmails, e)
		}
	}
	defSignup := "open"
	if len(c.AllowedEmails) > 0 {
		defSignup = "allowlist"
	}
	c.Signup = strings.ToLower(def(getenv("ROUTINE_SIGNUP"), defSignup))
	switch c.Signup {
	case "open", "closed":
	case "allowlist":
		if len(c.AllowedEmails) == 0 {
			return nil, fmt.Errorf("ROUTINE_SIGNUP=allowlist needs ROUTINE_ALLOWED_EMAILS")
		}
	default:
		return nil, fmt.Errorf("ROUTINE_SIGNUP must be open, allowlist or closed (got %q)", c.Signup)
	}

	if c.LocalLogin, err = boolEnv(getenv, "ROUTINE_LOCAL_LOGIN", true); err != nil {
		return nil, err
	}
	if c.TrustProxy, err = boolEnv(getenv, "ROUTINE_TRUST_PROXY", false); err != nil {
		return nil, err
	}
	if c.PublicOnly, err = boolEnv(getenv, "ROUTINE_OUTBOUND_PUBLIC_ONLY", false); err != nil {
		return nil, err
	}

	c.VAPIDSubject = getenv("ROUTINE_VAPID_SUBJECT")
	if c.VAPIDSubject == "" {
		if c.Secure() {
			c.VAPIDSubject = c.BaseURL.String()
		} else {
			host := c.BaseURL.Hostname()
			if ip := net.ParseIP(host); ip != nil || !strings.Contains(host, ".") {
				host = "localhost.invalid"
			}
			c.VAPIDSubject = "mailto:routine@" + host
		}
	}
	return c, nil
}

// Secure reports whether the public URL is HTTPS (cookies get the Secure flag).
func (c *Config) Secure() bool { return c.BaseURL.Scheme == "https" }

// URL joins a path onto the public base URL.
func (c *Config) URL(path string) string { return c.BaseURL.String() + path }

// EmailAllowed reports whether a new account with this email may be created
// through an identity provider in allowlist mode.
func (c *Config) EmailAllowed(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return false
	}
	for _, a := range c.AllowedEmails {
		if a == email || (strings.HasPrefix(a, "@") && email[at:] == a) {
			return true
		}
	}
	return false
}

// Secret reads KEY, or the file named by KEY_FILE (Docker secrets style).
func Secret(getenv func(string) string, key string) string {
	if v := getenv(key); v != "" {
		return v
	}
	if f := getenv(key + "_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func def(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return strings.TrimSpace(v)
}

func boolEnv(getenv func(string) string, key string, d bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(getenv(key))) {
	case "":
		return d, nil
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return d, fmt.Errorf("%s must be true or false (got %q)", key, getenv(key))
}
