# Self-hosting Routine

Routine is one small program (about 20 MB as a container) that keeps everything in one SQLite file. It needs
no other database, no Redis, and no outside services.

This guide uses **Ubuntu Server 24.04 LTS** with **Docker Engine** and **Docker Compose**. Other Linux
distributions work the same once Docker is installed.

- [1. Install Docker](#1-install-docker)
- [2. Start Routine](#2-start-routine)
- [3. HTTPS with your own domain](#3-https-with-your-own-domain)
- [Behind a reverse proxy you already run](#behind-a-reverse-proxy-you-already-run)
- [Without Docker](#without-docker-one-binary-and-systemd)
- [Accounts and sign-in](#accounts-and-sign-in)
- [Backups](#backups)
- [Upgrades](#upgrades)
- [Admin commands](#admin-commands)
- [Troubleshooting](#troubleshooting)

## 1. Install Docker

```sh
sudo apt update && sudo apt install -y ca-certificates curl
curl -fsSL https://get.docker.com | sudo sh
sudo usermod -aG docker "$USER"   # then log out and back in
```

(Or follow [Docker's install guide](https://docs.docker.com/engine/install/ubuntu/) step by step.)

## 2. Start Routine

```sh
mkdir ~/routine && cd ~/routine
curl -fsSLO https://raw.githubusercontent.com/tborwi/routine/main/compose.yaml
docker compose up -d
```

Open `http://<server>:8080` and tap **Create an account**. The first person to sign up has no special powers:
every account is separate and private. To stop strangers from signing up, see
[Accounts and sign-in](#accounts-and-sign-in).

The data lives in a Docker volume named after the folder, `routine_routine-data` here (the SQLite file
`routine.db`).

## 3. HTTPS with your own domain

Phones only show notifications for HTTPS sites, and a public address lets your watch app reach Routine
away from home. You need a domain name (for example `routine.example.com`) pointing at your server, and
ports 80 and 443 open to it.

```sh
cd ~/routine
curl -fsSLo .env https://raw.githubusercontent.com/tborwi/routine/main/.env.example
mkdir -p deploy && curl -fsSLo deploy/Caddyfile https://raw.githubusercontent.com/tborwi/routine/main/deploy/Caddyfile
nano .env
```

Set at least:

```sh
ROUTINE_DOMAIN=routine.example.com
ROUTINE_BASE_URL=https://routine.example.com
ROUTINE_TRUST_PROXY=true
ROUTINE_PORT=127.0.0.1:8080
```

Then start Routine together with Caddy, which gets and renews the certificate:

```sh
docker compose --profile https up -d
```

Use `--profile https` in every later `docker compose` command too (or put `COMPOSE_PROFILES=https` in `.env`).

## Behind a reverse proxy you already run

Point your proxy (nginx, Traefik, Caddy, HAProxy, a Cloudflare Tunnel, ...) at `http://<host>:8080`, then set
`ROUTINE_BASE_URL` to the public `https://` address and `ROUTINE_TRUST_PROXY=true` so Routine reads the
client address from `X-Forwarded-For` (or `CF-Connecting-IP`, `X-Real-IP`). Serve Routine at the root of a
(sub)domain: a path such as `https://example.com/routine` is not supported.

nginx example:

```nginx
server {
    listen 443 ssl http2;
    server_name routine.example.com;
    # ssl_certificate ... ;
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

## Without Docker: one binary and systemd

Download `routine-linux-amd64` (or `-arm64`) from the
[latest release](https://github.com/tborwi/routine/releases/latest), then:

```sh
sudo install -m 755 routine-linux-amd64 /usr/local/bin/routine
sudo useradd --system --home /var/lib/routine --shell /usr/sbin/nologin routine
sudo mkdir -p /etc/routine
sudo curl -fsSLo /etc/systemd/system/routine.service https://raw.githubusercontent.com/tborwi/routine/main/deploy/routine.service
sudo nano /etc/routine/routine.env       # ROUTINE_BASE_URL=..., see docs/CONFIG.md
sudo systemctl daemon-reload
sudo systemctl enable --now routine
```

The unit keeps the data in `/var/lib/routine` and runs Routine with a locked-down sandbox. Put a reverse proxy
with HTTPS in front of it as above. To build the binary yourself: `go build -o routine ./cmd/routine` (Go 1.26+).

## Accounts and sign-in

By default anyone who can open the page can create an account: the sign-in page links to a Create account page
(`/#create-account`, a link you can also send). For a family or a team:

- `ROUTINE_ALLOWED_EMAILS=you@example.com,@example.org` only lets those email addresses (or whole domains)
  create accounts, through an identity provider such as Google or your own OpenID Connect server.
- `ROUTINE_SIGNUP=closed` turns sign-up off and hides the Create account link. Create accounts yourself with
  `routine user add <name>`.
- `ROUTINE_LOCAL_LOGIN=false` hides username and password sign-in, leaving only identity providers.

Identity providers are turned on by setting their client ID and secret. `docker compose exec routine /routine providers`
lists all of them and the settings each one reads. The redirect (callback) URL to register at the provider is
`<ROUTINE_BASE_URL>/auth/<id>/callback`, for example `https://routine.example.com/auth/google/callback`.
Details: [CONFIG.md](CONFIG.md#identity-providers).

## Backups

Everything is in the data folder: `routine.db` (plus `routine.db-wal` and `routine.db-shm` while it runs).
The safest copy uses SQLite's own backup, which works while Routine runs:

```sh
docker run --rm -v routine_routine-data:/data -v "$PWD":/backup alpine \
  sh -c 'apk add --no-cache sqlite >/dev/null && sqlite3 /data/routine.db ".backup /backup/routine-$(date +%F).db"'
```

To restore, stop Routine, copy the backup over `routine.db` in the volume (and delete `routine.db-wal` and
`routine.db-shm`), then start it again. Each person can also export their own routine as JSON from Settings.

The Web Push keys are in the database too: keep the same database and phones keep getting notifications.

## Upgrades

```sh
cd ~/routine
docker compose pull && docker compose up -d     # add --profile https if you use it
```

The database is upgraded on start. Releases are listed on the
[releases page](https://github.com/tborwi/routine/releases); pin a version with `image: ghcr.io/tborwi/routine:0.1.0`
in `compose.yaml` if you prefer to upgrade by hand.

## Admin commands

Run them in the container (`docker compose exec routine /routine ...`) or with the binary:

| Command | What it does |
|---|---|
| `routine user list` | List accounts |
| `routine user add <name>` | Create a username/password account (asks for the password, or reads it from stdin) |
| `routine user passwd <name>` | Set a new password |
| `routine user delete <name>` | Delete an account and all its data |
| `routine providers` | List sign-in providers and their settings |
| `routine healthcheck` | Exit 0 when the server answers (used by the container's health check) |
| `routine version` | Print the version |

For example: `docker compose exec -it routine /routine user add sam`.

## Troubleshooting

- **"Phones only allow notifications on secure (https) addresses"**: open Routine through its `https://` address.
- **Watch app says it can't connect**: the watch must reach `ROUTINE_BASE_URL` on its own (Wi-Fi or LTE, or
  through the phone's Bluetooth link). An address that only works on your home network stops working away from home.
- **Sign-in with a provider fails with a redirect error**: the callback URL at the provider must match
  `<ROUTINE_BASE_URL>/auth/<id>/callback` exactly, including `https`.
- **Logs**: `docker compose logs -f routine`. Routine logs new accounts, watch pairings, each reminder sent and
  each failed delivery, by number only: never block names, passwords or tokens.
