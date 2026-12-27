# Configuration

Routine reads its settings from environment variables. With Docker Compose, put them in `.env` next to
`compose.yaml`; with systemd, in `/etc/routine/routine.env`. Restart Routine after a change.

Any variable that holds a secret (client secrets, private keys, and the extra provider settings) can instead be
read from a file: set `<NAME>_FILE=/run/secrets/...` (for Docker secrets).

## Server

| Variable | Default | What it does |
|---|---|---|
| `ROUTINE_BASE_URL` | `http://localhost:8080` | The address people open, e.g. `https://routine.example.com`. Used for sign-in redirects, pairing links and secure cookies. Must be the root of a (sub)domain, no path. |
| `ROUTINE_ADDR` | `:8080` | Where the server listens. |
| `ROUTINE_DATA_DIR` | `./data` (`/data` in the container) | Folder for `routine.db`. |
| `ROUTINE_TRUST_PROXY` | `false` | Set to `true` behind a reverse proxy, so rate limits use the client address from `CF-Connecting-IP`, `X-Real-IP` or `X-Forwarded-For`. Leave `false` when Routine faces the internet directly. |
| `ROUTINE_SIGNUP` | `open` (`allowlist` when `ROUTINE_ALLOWED_EMAILS` is set) | `open`: anyone can create an account. `allowlist`: only the addresses in `ROUTINE_ALLOWED_EMAILS`, through an identity provider. `closed`: nobody; create accounts with `routine user add`. |
| `ROUTINE_ALLOWED_EMAILS` | | Comma-separated email addresses, or whole domains written as `@example.com`. |
| `ROUTINE_LOCAL_LOGIN` | `true` | `false` turns off username and password sign-in, leaving only identity providers. |
| `ROUTINE_OUTBOUND_PUBLIC_ONLY` | `false` | `true` refuses webhooks, ntfy and Gotify addresses on private networks (`10.x`, `192.168.x`, `localhost`, ...). Turn it on for a server that strangers can sign up to. Leave it off to send to Home Assistant or a self-hosted ntfy at home. |
| `ROUTINE_VAPID_SUBJECT` | `ROUTINE_BASE_URL`, or `mailto:routine@<host>` | Contact address sent to browser push services, as `mailto:you@example.com` or an `https://` URL. |

Only for `compose.yaml`:

| Variable | Default | What it does |
|---|---|---|
| `ROUTINE_PORT` | `8080` | Host port for Routine. Use `127.0.0.1:8080` when Caddy or another proxy on the same host is in front. |
| `ROUTINE_DOMAIN` | `localhost` | The domain Caddy gets a certificate for (with `--profile https`). |

The Web Push keys (VAPID) are created on first start and kept in the database.

## Identity providers

Each provider is off until its client ID and secret are set. Register Routine as an app (OAuth client) at the
provider with this redirect URL:

```
<ROUTINE_BASE_URL>/auth/<id>/callback          e.g. https://routine.example.com/auth/github/callback
```

then set `ROUTINE_<ID>_CLIENT_ID` and `ROUTINE_<ID>_CLIENT_SECRET` (upper-case id), plus the extra settings
listed below. `routine providers` prints the same list.

| id | Provider | Extra settings |
|---|---|---|
| `google` | Google | |
| `apple` | Apple | `ROUTINE_APPLE_TEAM_ID`, `ROUTINE_APPLE_KEY_ID`, `ROUTINE_APPLE_PRIVATE_KEY` (the `.p8` key; `\n` for line breaks is fine). The client ID is your Services ID. No client secret: Routine makes it from the key. |
| `microsoft` | Microsoft (personal, work and school accounts) | optional `ROUTINE_MICROSOFT_TENANT` (`common`, `organizations`, `consumers` or a tenant ID; default `common`) |
| `facebook` | Facebook | |
| `x` | X (Twitter) | Use the app's API key and secret (OAuth 1.0a). |
| `github` | GitHub | |
| `gitlab` | GitLab | optional `ROUTINE_GITLAB_URL` for a self-managed GitLab |
| `amazon` | Login with Amazon | |
| `linkedin` | LinkedIn | |
| `yahoo` | Yahoo | |
| `discord` | Discord | |
| `slack` | Slack | |
| `twitch` | Twitch | |
| `okta` | Okta | `ROUTINE_OKTA_ORG_URL` (e.g. `https://example.okta.com`) |
| `auth0` | Auth0 | `ROUTINE_AUTH0_DOMAIN` (e.g. `example.us.auth0.com`) |
| `cognito` | Amazon Cognito | `ROUTINE_COGNITO_BASE_URL` (the user pool's domain URL) |
| `line` | LINE | |
| `kakao` | Kakao | |
| `naver` | NAVER | |
| `wechat` | WeChat | |
| `vk` | VK | |
| `yandex` | Yandex | |
| `nextcloud` | Nextcloud | `ROUTINE_NEXTCLOUD_URL` |
| `gitea` | Gitea or Forgejo | optional `ROUTINE_GITEA_URL` for your own server |
| `mastodon` | Mastodon | optional `ROUTINE_MASTODON_URL` (default `https://mastodon.social`) |

Example:

```sh
ROUTINE_GOOGLE_CLIENT_ID=1234567890-abc.apps.googleusercontent.com
ROUTINE_GOOGLE_CLIENT_SECRET=GOCSPX-...
```

### Any OpenID Connect server

For Authentik, Keycloak, Authelia, Zitadel, Kanidm, Pocket ID, Microsoft Entra ID, Okta, Google Workspace or any
other OpenID Connect provider:

```sh
ROUTINE_OIDC_ISSUER=https://auth.example.com/application/o/routine/
ROUTINE_OIDC_CLIENT_ID=routine
ROUTINE_OIDC_CLIENT_SECRET=...
ROUTINE_OIDC_LABEL=Example SSO          # the button text (default "Single sign-on")
# ROUTINE_OIDC_SCOPES=openid profile email
```

The redirect URL is `<ROUTINE_BASE_URL>/auth/oidc/callback`. The issuer is the address that serves
`/.well-known/openid-configuration` (you can also give the full discovery URL).

More than one OpenID Connect server: name them in `ROUTINE_OIDC_PROVIDERS` and give each its own settings.

```sh
ROUTINE_OIDC_PROVIDERS=work,family
ROUTINE_OIDC_WORK_ISSUER=https://login.work.example
ROUTINE_OIDC_WORK_CLIENT_ID=...
ROUTINE_OIDC_WORK_CLIENT_SECRET=...
ROUTINE_OIDC_FAMILY_ISSUER=https://auth.home.example
...
```

Their redirect URLs are `/auth/work/callback` and `/auth/family/callback` (a name that clashes with a built-in
provider gets an `oidc-` prefix, as in `/auth/oidc-google/callback`).

### How accounts and sign-in methods fit together

- The first sign-in with a provider creates a new account (if sign-up allows it). Routine never joins accounts
  by matching email addresses, so nobody can take over an account by showing up with the same address
  somewhere else.
- In Settings, a signed-in person can link more sign-in methods (and a password) to their account, and remove them.
- With `ROUTINE_SIGNUP=allowlist`, the email address the provider reports must be on the list, and a provider
  that says the address is unverified is refused. Prefer providers that verify addresses (Google, Apple,
  Microsoft, GitHub, your own OpenID Connect server); some (X, Mastodon) report no address at all.
- Sessions last 180 days and renew while used. Signing out ends the session on that device.
