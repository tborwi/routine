package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/url"
	"strings"
	"testing"
)

func TestTokensAndPasswords(t *testing.T) {
	a, b := NewToken(), NewToken()
	if a == b || len(a) != 43 {
		t.Fatalf("tokens %q %q", a, b)
	}
	h, err := HashPassword("correct horse")
	if err != nil || !CheckPassword(h, "correct horse") || CheckPassword(h, "wrong") || CheckPassword("", "") {
		t.Fatal("password check")
	}
	for _, u := range []string{"ab", "has space", "x<y", strings.Repeat("a", 41)} {
		if ValidUsername(u) {
			t.Errorf("%q accepted", u)
		}
	}
	if !ValidUsername("pat.lee@home") {
		t.Error("valid username refused")
	}
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		c := NewPairCode()
		if len(c) != 6 || strings.ContainsAny(c, "01OI") {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 190 {
		t.Fatal("pair codes repeat too often")
	}
	if NormalizePairCode(" k7q-m4z ") != "K7QM4Z" {
		t.Fatal("normalize")
	}
}

func applePEM(t *testing.T) string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// TestCatalog turns every built-in provider on with fake credentials and
// checks it builds a sign-in URL that carries our state and callback.
func TestCatalog(t *testing.T) {
	env := map[string]string{
		"ROUTINE_APPLE_TEAM_ID": "TEAM123456", "ROUTINE_APPLE_KEY_ID": "KEY1234567",
		// as one env line, with \n escapes, the way Docker env files carry it
		"ROUTINE_APPLE_PRIVATE_KEY": strings.ReplaceAll(applePEM(t), "\n", `\n`),
		"ROUTINE_OKTA_ORG_URL":      "https://dev-1.okta.com",
		"ROUTINE_AUTH0_DOMAIN":      "tenant.eu.auth0.com",
		"ROUTINE_COGNITO_BASE_URL":  "https://pool.auth.us-east-1.amazoncognito.com",
		"ROUTINE_NEXTCLOUD_URL":     "https://cloud.example.com",
		"ROUTINE_MICROSOFT_TENANT":  "organizations",
	}
	for _, id := range CatalogIDs() {
		p := "ROUTINE_" + strings.ToUpper(id) + "_"
		env[p+"CLIENT_ID"] = id + "-client"
		if id != "apple" {
			env[p+"CLIENT_SECRET"] = "secret"
		}
	}
	reg, warn := NewRegistry("https://routine.example", func(k string) string { return env[k] })
	if len(warn) != 0 {
		t.Fatalf("warnings: %v", warn)
	}
	if got := len(reg.List()); got != len(catalog) {
		t.Fatalf("%d providers on, want %d", got, len(catalog))
	}
	network := map[string]bool{"linkedin": true, "yahoo": true, "slack": true, "x": true} // fetch at start
	for _, info := range reg.List() {
		if network[info.ID] {
			continue
		}
		p, _, err := reg.Get(info.ID)
		if err != nil {
			t.Errorf("%s: %v", info.ID, err)
			continue
		}
		sess, err := p.BeginAuth("st4te")
		if err != nil {
			t.Errorf("%s BeginAuth: %v", info.ID, err)
			continue
		}
		raw, err := sess.GetAuthURL()
		if err != nil {
			t.Errorf("%s GetAuthURL: %v", info.ID, err)
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" {
			t.Errorf("%s: auth URL %q", info.ID, raw)
			continue
		}
		q := u.Query()
		cb := q.Get("redirect_uri")
		if cb == "" {
			cb = q.Get("redirect_url")
		}
		if q.Get("state") != "st4te" || cb != "https://routine.example/auth/"+info.ID+"/callback" {
			t.Errorf("%s: auth URL %q lacks state or callback", info.ID, raw)
		}
		if _, err := p.UnmarshalSession(sess.Marshal()); err != nil {
			t.Errorf("%s: session round trip: %v", info.ID, err)
		}
	}
	if !strings.Contains(mustURL(t, reg, "microsoft"), "/organizations/") {
		t.Error("Microsoft tenant ignored")
	}
	if !strings.Contains(mustURL(t, reg, "apple"), "response_mode=form_post") {
		t.Error("Apple must use form_post to get the email")
	}
}

func mustURL(t *testing.T, r *Registry, id string) string {
	p, _, err := r.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := p.BeginAuth("x")
	u, _ := s.GetAuthURL()
	return u
}

func TestPartialConfigWarns(t *testing.T) {
	env := map[string]string{
		"ROUTINE_GOOGLE_CLIENT_ID":             "only-id",
		"ROUTINE_GITHUB_CLIENT_SECRET":         "only-secret",
		"ROUTINE_APPLE_CLIENT_ID":              "x", // no key
		"ROUTINE_OIDC_ISSUER":                  "https://id.example.com",
		"ROUTINE_OIDC_PROVIDERS":               "authentik, google",
		"ROUTINE_OIDC_AUTHENTIK_ISSUER":        "https://auth.example.com/application/o/routine/",
		"ROUTINE_OIDC_AUTHENTIK_CLIENT_ID":     "a",
		"ROUTINE_OIDC_AUTHENTIK_CLIENT_SECRET": "b",
	}
	reg, warn := NewRegistry("https://r.example", func(k string) string { return env[k] })
	if len(warn) != 4 { // google, github, apple and the bare oidc are half set
		t.Errorf("warnings: %v", warn)
	}
	ids := []string{}
	for _, p := range reg.List() {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "authentik" {
		t.Fatalf("enabled %v (warnings %v)", ids, warn)
	}
	if reg.Label("authentik") != "Authentik" || reg.Label("google") != "Google" {
		t.Fatal("labels")
	}
}
