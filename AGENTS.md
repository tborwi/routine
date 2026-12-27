# Notes for contributors and coding agents

Routine: a self-hosted, smartwatch-centered routine planner. Go server with an embedded plain-JavaScript web app,
SQLite storage, and a Wear OS companion app. MIT licensed. Repo: https://github.com/tborwi/routine (public).

## Layout

| Path | What |
|---|---|
| `cmd/routine/main.go` | entry point: `serve` and the admin commands (`user`, `providers`, `healthcheck`, `version`) |
| `internal/config` | settings from environment variables |
| `internal/store` | SQLite (modernc, pure Go), schema migrations via `PRAGMA user_version` |
| `internal/auth` | passwords, tokens, pairing codes, identity providers (goth) and generic OpenID Connect |
| `internal/server` | HTTP API, sign-in flows, watch API, security headers and same-origin checks |
| `internal/sched` | the 5-second scheduler: finds blocks that start now (exactly once per occurrence) |
| `internal/notify` | Web Push, ntfy, Pushover, Gotify, webhooks; message text and vibration patterns |
| `web/` | the phone web app (no build step): `index.html`, `app.js`, `style.css`, `sw.js`, icons |
| `e2e/` | browser checks with playwright-core against a real server |
| `watch/wearos/` | Wear OS app (Java, no libraries) |
| `docs/` | self-hosting, configuration, watches, API |

## Build and check

```sh
go build -o routine ./cmd/routine && ./routine            # http://localhost:8080
gofmt -l . ; go vet ./... ; go test ./...                 # before every commit
cd e2e && npm ci && npm test                              # needs Chrome/Chromium (CHROME=/path)
cd watch/wearos && ./build.sh                             # Wear OS APK via Docker
```

`npm run screenshots` (in `e2e/`) refreshes the phone images in `docs/img`.

## Conventions

- Keep it dead simple: no frontend framework, no new services. A new dependency needs a strong reason.
- Plain, short UI text. Every user-facing change also updates `docs/`.
- Times in a routine are minutes after midnight in the account's time zone; `days` is a bit mask (Sunday = 1).
- Never log block names, passwords or tokens.
- Watch API changes must stay backward compatible (`v` in the schedule answer), since watch apps update slowly.
- Releases: push a tag `vX.Y.Z`; `.github/workflows/release.yml` publishes the image, binaries and the signed APK.
