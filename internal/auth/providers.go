package auth

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/markbates/goth"
	"github.com/markbates/goth/providers/amazon"
	"github.com/markbates/goth/providers/apple"
	"github.com/markbates/goth/providers/auth0"
	"github.com/markbates/goth/providers/azureadv2"
	"github.com/markbates/goth/providers/cognito"
	"github.com/markbates/goth/providers/discord"
	"github.com/markbates/goth/providers/facebook"
	"github.com/markbates/goth/providers/gitea"
	"github.com/markbates/goth/providers/github"
	"github.com/markbates/goth/providers/gitlab"
	"github.com/markbates/goth/providers/google"
	"github.com/markbates/goth/providers/kakao"
	"github.com/markbates/goth/providers/line"
	"github.com/markbates/goth/providers/mastodon"
	"github.com/markbates/goth/providers/naver"
	"github.com/markbates/goth/providers/nextcloud"
	"github.com/markbates/goth/providers/okta"
	"github.com/markbates/goth/providers/openidConnect"
	"github.com/markbates/goth/providers/twitch"
	"github.com/markbates/goth/providers/twitterv2"
	"github.com/markbates/goth/providers/vk"
	"github.com/markbates/goth/providers/wechat"
	"github.com/markbates/goth/providers/yandex"

	"github.com/tborwi/routine/internal/config"
)

// ProviderInfo is what the sign-in page shows for one provider.
type ProviderInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// vals are the settings found in the environment for one provider.
type vals struct {
	id, secret string
	x          map[string]string
}

type spec struct {
	id, label string
	required  []string // extra settings that must be present, e.g. TEAM_ID
	optional  []string
	noSecret  bool          // the client secret is generated (Apple)
	oauth1    bool          // OAuth 1.0a: the provider does not echo a state parameter
	refresh   time.Duration // rebuild the provider this often (0 = never)
	build     func(v vals, callback string) (goth.Provider, error)
}

func oidc(discovery string) func(vals, string) (goth.Provider, error) {
	return func(v vals, cb string) (goth.Provider, error) {
		return openidConnect.New(v.id, v.secret, cb, discovery, "openid", "profile", "email")
	}
}

func trimURL(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// catalog lists every built-in provider. Each is turned on by setting
// ROUTINE_<ID>_CLIENT_ID and ROUTINE_<ID>_CLIENT_SECRET (plus the extras named).
var catalog = []spec{
	{id: "google", label: "Google", build: func(v vals, cb string) (goth.Provider, error) {
		return google.New(v.id, v.secret, cb, "email", "profile"), nil
	}},
	{id: "apple", label: "Apple", noSecret: true, required: []string{"TEAM_ID", "KEY_ID", "PRIVATE_KEY"},
		refresh: 24 * time.Hour, build: func(v vals, cb string) (goth.Provider, error) {
			key := strings.ReplaceAll(v.x["PRIVATE_KEY"], `\n`, "\n")
			now := time.Now()
			secret, err := apple.MakeSecret(apple.SecretParams{
				PKCS8PrivateKey: key, TeamId: v.x["TEAM_ID"], KeyId: v.x["KEY_ID"], ClientId: v.id,
				Iat: int(now.Unix()), Exp: int(now.Add(30 * 24 * time.Hour).Unix()),
			})
			if err != nil {
				return nil, fmt.Errorf("apple private key: %w", err)
			}
			return apple.New(v.id, *secret, cb, nil, apple.ScopeName, apple.ScopeEmail), nil
		}},
	{id: "microsoft", label: "Microsoft", optional: []string{"TENANT"}, build: func(v vals, cb string) (goth.Provider, error) {
		tenant := v.x["TENANT"]
		if tenant == "" {
			tenant = string(azureadv2.CommonTenant)
		}
		return azureadv2.New(v.id, v.secret, cb, azureadv2.ProviderOptions{Tenant: azureadv2.TenantType(tenant)}), nil
	}},
	{id: "facebook", label: "Facebook", build: func(v vals, cb string) (goth.Provider, error) {
		return facebook.New(v.id, v.secret, cb, "email", "public_profile"), nil
	}},
	{id: "x", label: "X", oauth1: true, build: func(v vals, cb string) (goth.Provider, error) {
		return twitterv2.NewAuthenticate(v.id, v.secret, cb), nil
	}},
	{id: "github", label: "GitHub", build: func(v vals, cb string) (goth.Provider, error) {
		return github.New(v.id, v.secret, cb, "read:user", "user:email"), nil
	}},
	{id: "gitlab", label: "GitLab", optional: []string{"URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		if u := trimURL(v.x["URL"]); u != "" {
			return gitlab.NewCustomisedURL(v.id, v.secret, cb, u+"/oauth/authorize", u+"/oauth/token",
				u+"/api/v4/user", "read_user"), nil
		}
		return gitlab.New(v.id, v.secret, cb, "read_user"), nil
	}},
	{id: "amazon", label: "Amazon", build: func(v vals, cb string) (goth.Provider, error) {
		return amazon.New(v.id, v.secret, cb, "profile"), nil
	}},
	{id: "linkedin", label: "LinkedIn", refresh: 24 * time.Hour,
		build: oidc("https://www.linkedin.com/oauth/.well-known/openid-configuration")},
	{id: "yahoo", label: "Yahoo", refresh: 24 * time.Hour,
		build: oidc("https://api.login.yahoo.com/.well-known/openid-configuration")},
	{id: "discord", label: "Discord", build: func(v vals, cb string) (goth.Provider, error) {
		return discord.New(v.id, v.secret, cb, discord.ScopeIdentify, discord.ScopeEmail), nil
	}},
	{id: "slack", label: "Slack", refresh: 24 * time.Hour,
		build: oidc("https://slack.com/.well-known/openid-configuration")},
	{id: "twitch", label: "Twitch", build: func(v vals, cb string) (goth.Provider, error) {
		return twitch.New(v.id, v.secret, cb, twitch.ScopeUserReadEmail), nil
	}},
	{id: "okta", label: "Okta", required: []string{"ORG_URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		return okta.New(v.id, v.secret, trimURL(v.x["ORG_URL"]), cb, "openid", "profile", "email"), nil
	}},
	{id: "auth0", label: "Auth0", required: []string{"DOMAIN"}, build: func(v vals, cb string) (goth.Provider, error) {
		return auth0.New(v.id, v.secret, cb, v.x["DOMAIN"], "openid", "profile", "email"), nil
	}},
	{id: "cognito", label: "Amazon Cognito", required: []string{"BASE_URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		return cognito.New(v.id, v.secret, trimURL(v.x["BASE_URL"]), cb, "openid", "profile", "email"), nil
	}},
	{id: "line", label: "LINE", build: func(v vals, cb string) (goth.Provider, error) {
		return line.New(v.id, v.secret, cb, "openid", "profile", "email"), nil
	}},
	{id: "kakao", label: "Kakao", build: func(v vals, cb string) (goth.Provider, error) {
		return kakao.New(v.id, v.secret, cb), nil
	}},
	{id: "naver", label: "NAVER", build: func(v vals, cb string) (goth.Provider, error) {
		return naver.New(v.id, v.secret, cb), nil
	}},
	{id: "wechat", label: "WeChat", build: func(v vals, cb string) (goth.Provider, error) {
		return wechat.New(v.id, v.secret, cb, wechat.WECHAT_LANG_EN), nil
	}},
	{id: "vk", label: "VK", build: func(v vals, cb string) (goth.Provider, error) {
		return vk.New(v.id, v.secret, cb, "email"), nil
	}},
	{id: "yandex", label: "Yandex", build: func(v vals, cb string) (goth.Provider, error) {
		return yandex.New(v.id, v.secret, cb, "login:email", "login:info"), nil
	}},
	{id: "nextcloud", label: "Nextcloud", required: []string{"URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		return nextcloud.NewCustomisedDNS(v.id, v.secret, cb, trimURL(v.x["URL"])), nil
	}},
	{id: "gitea", label: "Gitea", optional: []string{"URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		if u := trimURL(v.x["URL"]); u != "" {
			return gitea.NewCustomisedURL(v.id, v.secret, cb, u+"/login/oauth/authorize",
				u+"/login/oauth/access_token", u+"/api/v1/user"), nil
		}
		return gitea.New(v.id, v.secret, cb), nil
	}},
	{id: "mastodon", label: "Mastodon", optional: []string{"URL"}, build: func(v vals, cb string) (goth.Provider, error) {
		if u := trimURL(v.x["URL"]); u != "" {
			return mastodon.NewCustomisedURL(v.id, v.secret, cb, u, "read:accounts"), nil
		}
		return mastodon.New(v.id, v.secret, cb, "read:accounts"), nil
	}},
}

// CatalogIDs lists the built-in provider ids (for docs and tests).
func CatalogIDs() []string {
	ids := make([]string, len(catalog))
	for i, s := range catalog {
		ids[i] = s.id
	}
	return ids
}

type active struct {
	info  ProviderInfo
	spec  spec
	vals  vals
	prov  goth.Provider
	built time.Time
}

// Registry holds the providers this server has credentials for. Providers
// are built on first use, so a slow or offline identity server never stops
// Routine from starting.
type Registry struct {
	base  string
	mu    sync.Mutex
	byID  map[string]*active
	order []string
}

// NewRegistry reads provider settings from getenv. It returns warnings for
// providers that are only partly configured.
func NewRegistry(baseURL string, getenv func(string) string) (*Registry, []string) {
	r := &Registry{base: strings.TrimRight(baseURL, "/"), byID: map[string]*active{}}
	var warn []string
	for _, s := range catalog {
		p := "ROUTINE_" + strings.ToUpper(s.id) + "_"
		v := vals{id: getenv(p + "CLIENT_ID"), secret: config.Secret(getenv, p+"CLIENT_SECRET"), x: map[string]string{}}
		for _, k := range append(append([]string{}, s.required...), s.optional...) {
			v.x[k] = config.Secret(getenv, p+k)
		}
		if v.id == "" {
			if v.secret != "" {
				warn = append(warn, p+"CLIENT_SECRET is set but "+p+"CLIENT_ID is not: "+s.label+" sign-in is off")
			}
			continue
		}
		missing := []string{}
		if v.secret == "" && !s.noSecret {
			missing = append(missing, p+"CLIENT_SECRET")
		}
		for _, k := range s.required {
			if v.x[k] == "" {
				missing = append(missing, p+k)
			}
		}
		if len(missing) > 0 {
			warn = append(warn, s.label+" sign-in is off: missing "+strings.Join(missing, ", "))
			continue
		}
		r.add(&active{info: ProviderInfo{ID: s.id, Label: s.label}, spec: s, vals: v})
	}

	// Generic OpenID Connect: ROUTINE_OIDC_* for one server, or a list of names
	// in ROUTINE_OIDC_PROVIDERS with ROUTINE_OIDC_<NAME>_* each.
	type oidcDef struct{ id, prefix, label string }
	defs := []oidcDef{{"oidc", "ROUTINE_OIDC_", "Single sign-on"}}
	for _, n := range strings.Split(getenv("ROUTINE_OIDC_PROVIDERS"), ",") {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		id := n
		if inCatalog(id) || id == "oidc" || !validID(id) {
			id = "oidc-" + n
		}
		label := strings.ToUpper(n[:1]) + n[1:]
		defs = append(defs, oidcDef{id, "ROUTINE_OIDC_" + strings.ToUpper(strings.ReplaceAll(n, "-", "_")) + "_", label})
	}
	for _, d := range defs {
		issuer := trimURL(getenv(d.prefix + "ISSUER"))
		v := vals{id: getenv(d.prefix + "CLIENT_ID"), secret: config.Secret(getenv, d.prefix+"CLIENT_SECRET"), x: map[string]string{}}
		if issuer == "" && v.id == "" {
			continue
		}
		if issuer == "" || v.id == "" || v.secret == "" {
			warn = append(warn, "OpenID Connect "+d.id+" is off: set "+d.prefix+"ISSUER, CLIENT_ID and CLIENT_SECRET")
			continue
		}
		discovery := issuer
		if !strings.Contains(discovery, "/.well-known/") {
			discovery += "/.well-known/openid-configuration"
		}
		scopes := strings.Fields(strings.ReplaceAll(getenv(d.prefix+"SCOPES"), ",", " "))
		if len(scopes) == 0 {
			scopes = []string{"openid", "profile", "email"}
		}
		label := d.label
		if l := strings.TrimSpace(getenv(d.prefix + "LABEL")); l != "" {
			label = l
		}
		name := d.id
		r.add(&active{info: ProviderInfo{ID: d.id, Label: label}, vals: v, spec: spec{
			id: d.id, label: label, refresh: 24 * time.Hour,
			build: func(v vals, cb string) (goth.Provider, error) {
				return openidConnect.NewNamed(name, v.id, v.secret, cb, discovery, scopes...)
			},
		}})
	}
	return r, warn
}

func inCatalog(id string) bool {
	for _, s := range catalog {
		if s.id == id {
			return true
		}
	}
	return false
}

func validID(id string) bool {
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return id != ""
}

func (r *Registry) add(a *active) {
	r.byID[a.info.ID] = a
	r.order = append(r.order, a.info.ID)
}

// List returns the configured providers in catalog order.
func (r *Registry) List() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id].info)
	}
	return out
}

// Label returns a provider's display name (the id when unknown).
func (r *Registry) Label(id string) string {
	if a, ok := r.byID[id]; ok {
		return a.info.Label
	}
	for _, s := range catalog {
		if s.id == id {
			return s.label
		}
	}
	return id
}

// Callback is the redirect URL to register at the provider.
func (r *Registry) Callback(id string) string { return r.base + "/auth/" + id + "/callback" }

// Get returns a ready provider and whether it is OAuth 1.0a.
func (r *Registry) Get(id string) (goth.Provider, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.byID[id]
	if !ok {
		return nil, false, fmt.Errorf("unknown provider %q", id)
	}
	if a.prov == nil || (a.spec.refresh > 0 && time.Since(a.built) > a.spec.refresh) {
		p, err := a.spec.build(a.vals, r.Callback(id))
		if err != nil {
			if a.prov != nil { // keep the old one if a refresh fails
				return a.prov, a.spec.oauth1, nil
			}
			return nil, false, fmt.Errorf("%s: %w", a.info.Label, err)
		}
		a.prov, a.built = p, time.Now()
	}
	return a.prov, a.spec.oauth1, nil
}

// EnvHelp lists, per built-in provider, the environment variables it reads.
func EnvHelp() []string {
	out := []string{}
	for _, s := range catalog {
		p := "ROUTINE_" + strings.ToUpper(s.id) + "_"
		vars := []string{p + "CLIENT_ID"}
		if !s.noSecret {
			vars = append(vars, p+"CLIENT_SECRET")
		}
		for _, k := range s.required {
			vars = append(vars, p+k)
		}
		for _, k := range s.optional {
			vars = append(vars, "["+p+k+"]")
		}
		out = append(out, fmt.Sprintf("%-10s %s", s.id, strings.Join(vars, " ")))
	}
	sort.Strings(out)
	return out
}
