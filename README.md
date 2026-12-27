# Routine

A dead simple routine planner built around your smartwatch. Plan your day on your phone by dragging
blocks up and down. When a block starts, your watch buzzes, with the strength and length you chose.

<p align="center">
  <img src="docs/img/phone-day.png" width="200" alt="The day view: a moment, a small task and a big appointment on a timeline">
  <img src="docs/img/phone-editor.png" width="200" alt="Editing a block: kind, start, length, days, buzz">
  <img src="docs/img/phone-settings.png" width="200" alt="Watch settings: vibration intensity, vibration duration, show activity name">
  <img src="docs/img/phone-dark.png" width="200" alt="The day view in dark mode">
</p>
<p align="center">
  <img src="docs/img/watch.png" width="420" alt="The Routine Wear OS app listing what's next, and a reminder on the watch">
</p>

- **Three kinds of blocks.** **Big** is an appointment (a start and an end). **Small** is a task.
  **Moment** is a single point in time, like "take your pills" or "leave for school".
- **Drag to plan.** Drag blocks up and down the day, drag the bottom edge to change the length, drag a new
  block in from the bottom bar, tap one to edit. Works with touch, mouse and keyboard.
- **Repeats by weekday.** Every day, weekdays, weekends, or any days you pick.
- **Your watch, your buzz.** One settings page: vibration **intensity**, vibration **duration**, and whether to
  **show the activity name** on the watch (off = the watch only says "Appointment", "Task" or "Moment").
- **Every major watch.** A native Wear OS app plays your exact vibration; every other watch gets the buzz through
  phone notifications (see [which watches](#watches)).
- **Sign in your way.** Username and password, or about 25 identity providers (Google, Apple, Microsoft,
  GitHub, Facebook, ...) plus any OpenID Connect server (Authentik, Keycloak, Authelia, Zitadel, ...).
- **You stay in control.** Self-hosted, one small container, one SQLite file. No tracking, no ads, no outside
  calls except the notification services and sign-in providers you turn on. Export, import or delete
  everything at any time.

## Run it

Routine runs anywhere Docker runs. The guide uses **Ubuntu Server LTS** with **Docker Engine and Docker Compose**,
the most common way to self-host on Linux; any other Linux distribution with Docker works the same way.

```sh
mkdir routine && cd routine
curl -fsSLO https://raw.githubusercontent.com/tborwi/routine/main/compose.yaml
docker compose up -d
```

Open http://localhost:8080 and tap **Create an account**. That's a working Routine for one computer.

Phones only allow notifications from **HTTPS** sites, so for real use put Routine on a domain name. The compose
file includes [Caddy](https://caddyserver.com), which gets a certificate for you:

```sh
curl -fsSLo .env https://raw.githubusercontent.com/tborwi/routine/main/.env.example
mkdir -p deploy && curl -fsSLo deploy/Caddyfile https://raw.githubusercontent.com/tborwi/routine/main/deploy/Caddyfile
nano .env            # set ROUTINE_DOMAIN and ROUTINE_BASE_URL to your domain
docker compose --profile https up -d
```

More in [docs/SELF-HOSTING.md](docs/SELF-HOSTING.md): an existing reverse proxy, running without Docker
(one binary and a systemd unit), backups, upgrades, and the admin commands. Every setting is in
[docs/CONFIG.md](docs/CONFIG.md).

## Watches

| Watch | How it buzzes | Your intensity and duration |
|---|---|---|
| **Wear OS**: Pixel Watch, Galaxy Watch 4 and newer, TicWatch, OnePlus, Fossil, Xiaomi Watch 2 and others | The [Routine watch app](watch/wearos/README.md): exact alarms on the watch, works without the phone | Exact |
| **Apple Watch** | Routine on the iPhone Home Screen (iOS 16.4+) sends notifications; the watch shows them | Watch's own buzz |
| **Samsung** Galaxy Watch (older Tizen models), **Garmin**, **Fitbit**, **Amazfit / Zepp**, **Huawei / Honor**, **Xiaomi / Redmi**, **Withings**, **Polar**, **Suunto**, **Coros** and other watches and bands | Notifications on the paired phone, which the watch mirrors | Watch's own buzz; Routine sets the closest priority |

Phone notifications can come from the Routine web app itself (Web Push, built in) or from
[ntfy](https://ntfy.sh), [Pushover](https://pushover.net) or [Gotify](https://gotify.net). A **webhook** sends each
reminder to Home Assistant, Node-RED or your own code. Details and per-brand tips: [docs/WATCHES.md](docs/WATCHES.md).

## For developers

- Go server (`cmd/routine`, `internal/`) with the web app embedded (`web/`: plain HTML, CSS and JavaScript, no
  build step). The only database is SQLite.
- `go test ./...` runs the server tests. `cd e2e && npm ci && npm test` drives the web app in headless Chrome
  (build the server first: `go build -o routine ./cmd/routine`).
- The Wear OS app is in [watch/wearos](watch/wearos/README.md) (Java, no libraries). `./build.sh` builds it in Docker.
- The REST API, the watch API, the webhook format and the export format: [docs/API.md](docs/API.md).
  Watch apps for other platforms can use the same pairing and schedule API.

Contributions are welcome: open an issue or a pull request. Security problems: see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
