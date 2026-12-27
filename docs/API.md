# API

Everything the web app does goes through this JSON API, so you can script Routine or write your own client.

- [Basics](#basics)
- [Accounts](#accounts)
- [Blocks](#blocks)
- [Delivery: phones, apps and watches](#delivery-phones-apps-and-watches)
- [Watch API](#watch-api) (for watch apps)
- [Webhooks](#webhooks)
- [Export format](#export-format)

## Basics

- Requests and responses are JSON. Send `Content-Type: application/json` with every `POST`.
- Errors come back as `{"error": "message"}` with a 4xx or 5xx status.
- **Signing in** gives a session cookie (`routine_session`, HttpOnly, 180 days, renewed while used). Scripts can sign
  in with a username and password and keep the cookie:

  ```sh
  curl -c jar -H 'Content-Type: application/json' -d '{"username":"sam","password":"..."}' https://routine.example.com/api/auth/login
  curl -b jar https://routine.example.com/api/blocks
  ```

- Browsers may only change things from Routine's own pages: a write that a browser marks as cross-site
  (`Sec-Fetch-Site` or `Origin`) is refused. Clients that send neither header, such as curl or watch apps, are fine.
- **Days** are a bit mask: Sunday 1, Monday 2, Tuesday 4, Wednesday 8, Thursday 16, Friday 32, Saturday 64.
  Every day is 127, weekdays 62, weekends 65.
- **Times** in a routine are minutes after midnight (`start_min`, 0-1439) in the account's time zone.
  Timestamps elsewhere are Unix seconds.

`GET /api/config` (no sign-in needed) describes the server: version, sign-in providers, whether username sign-up
is open, the Web Push public key, the notification app types and their fields, and the vibration duration limits.
`GET /healthz` answers `ok`.

## Accounts

| Request | Body | Answer |
|---|---|---|
| `POST /api/auth/signup` | `{"username", "password", "name"?, "timezone"?, "clock"?}` | the account; signs in |
| `POST /api/auth/login` | `{"username", "password"}` | the account; signs in |
| `POST /api/auth/logout` | | ends this session |
| `GET /auth/{provider}` | | starts sign-in with an identity provider (a browser redirect); add `?link=1` to link it to the signed-in account |
| `GET /api/me` | | the account (below) |
| `PATCH /api/me` | any of `name`, `timezone`, `tz_auto`, `clock` (`"12"` or `"24"`), `vibe_intensity` (0-100), `vibe_duration_ms` (100-5000), `show_name` | the account |
| `PUT /api/me/password` | `{"password", "current_password"?, "username"?}` | sets or changes the password (`username` when adding a password to a provider-only account) |
| `DELETE /api/me/identities/{provider}/{subject}` | | unlinks a sign-in method (the last one can't be removed) |
| `DELETE /api/me` | `{"confirm": "delete"}` | deletes the account and everything in it |

The account:

```json
{
  "id": 1, "name": "Sam", "email": "sam@example.com", "username": "sam", "has_password": true,
  "timezone": "America/Chicago", "tz_auto": true, "clock": "12",
  "settings": { "vibe_intensity": 70, "vibe_duration_ms": 600, "show_name": true },
  "identities": [ { "provider": "google", "label": "Google", "subject": "1234", "email": "sam@example.com", "name": "Sam", "created_at": 1798000000 } ],
  "created_at": 1798000000
}
```

`tz_auto: true` means the web app keeps the time zone in step with the phone.

## Blocks

| Request | Body | Answer |
|---|---|---|
| `GET /api/blocks` | | `{"blocks": [...], "rev": 42}` |
| `POST /api/blocks` | a block without `id` | `201` and the block |
| `PATCH /api/blocks/{id}` | any block fields | the block |
| `DELETE /api/blocks/{id}` | | `204` |

```json
{ "id": 7, "kind": "big", "title": "Focus time", "start_min": 540, "duration_min": 120,
  "days": 62, "notify": true, "created_at": 1798000000, "updated_at": 1798000000 }
```

- `kind`: `big` (an appointment), `small` (a task) or `moment` (a point in time; `duration_min` is always 0).
- `title`: up to 120 characters. `notify: false` keeps the block on the plan without buzzing.
- A new big block lasts 60 minutes and a small one 15 unless you say otherwise; a block ends by midnight.
- An account holds up to 500 blocks. `rev` goes up with every change, so clients can tell when to refetch.

## Delivery: phones, apps and watches

`GET /api/delivery` lists where buzzes go:

```json
{
  "push":     [ { "id": 3, "label": "Android · Chrome", "created_at": 1798000000, "last_ok_at": 1798000500, "last_error": "" } ],
  "channels": [ { "id": 2, "type": "ntfy", "label": "ntfy", "config": { "url": "https://ntfy.sh/...", "token": "••••" },
                  "enabled": true, "created_at": 1798000000, "last_ok_at": 0, "last_error": "" } ],
  "devices":  [ { "id": 1, "platform": "wearos", "name": "Pixel Watch 3", "created_at": 1798000000, "last_seen_at": 1798000900 } ]
}
```

| Request | Body | What it does |
|---|---|---|
| `POST /api/push` | a browser `PushSubscription` (`{"endpoint", "keys": {"p256dh", "auth"}}`) plus `"label"` | adds this browser |
| `DELETE /api/push/{id}` | | removes a browser |
| `POST /api/channels` | `{"type", "label", "config", "enabled"}` | adds ntfy, Pushover, Gotify or a webhook; `GET /api/config` lists each type's `config` fields |
| `PATCH /api/channels/{id}` | any of `label`, `config`, `enabled` | secret fields are listed masked (`••••abcd`); send a masked value back to keep it |
| `DELETE /api/channels/{id}` | | |
| `POST /api/test` | `{"target": ""}`, or `"push:3"` / `"channel:2"` for one | sends a test buzz; answers `{"results": [{"target", "type", "label", "ok", "error"}]}` |
| `POST /api/pair/approve` | `{"code": "ABC-123"}` | pairs the watch showing that code (dashes, spaces and case don't matter) |
| `DELETE /api/devices/{id}` | | unpairs a watch; its token stops working at once |

## Watch API

A watch app pairs once with a code, then fetches its routine with a bearer token. The token belongs to the
watch alone: removing the watch in Settings (or unpairing it on the watch) turns it off.

### 1. Start pairing (on the watch)

```http
POST /api/pair/start
{"platform": "wearos", "name": "Pixel Watch 3"}
```

`platform` is one of `wearos`, `watchos`, `garmin`, `zepp`, `pebble`, `fitbit`, `tizen`, `harmonyos`, `other`.

```json
{ "code": "ABC-123", "poll": "<secret>", "expires_in": 600, "interval": 3, "pair_url": "https://routine.example.com/#pair=ABC123" }
```

Show `code` (and optionally `pair_url` as a QR code: it opens the phone app with the code filled in). Keep `poll` secret.

### 2. Wait for approval

Every `interval` seconds:

```http
POST /api/pair/poll
{"poll": "<secret>"}
```

- `200 {"status": "pending"}`: keep waiting.
- `200 {"status": "approved", "token": "<device token>", "device_id": 1, "name": "Sam"}`: done. The token is sent
  only once; store it.
- `410 {"status": "expired"}`: the code ran out (10 minutes); start again.

### 3. Fetch the routine

```http
GET /api/watch/schedule?hours=36
Authorization: Bearer <device token>
```

```json
{
  "v": 1, "rev": 42, "name": "Sam", "timezone": "America/Chicago", "clock": "12",
  "settings": { "intensity": 70, "duration_ms": 600, "show_name": true, "clock": "12" },
  "pattern": [35, 15, 35, 15, ...],
  "blocks": [ { "id": 7, "kind": "big", "title": "Focus time", "start_min": 540, "duration_min": 120, "days": 62, "notify": true } ],
  "events": [ { "block_id": 7, "kind": "big", "title": "Focus time", "body": "9:00–11:00 AM", "at": 1798380000, "end": 1798387200 } ],
  "server_time": 1798379000,
  "device": { "id": "1", "name": "Pixel Watch 3" }
}
```

- `blocks` is the whole routine, so a watch can work out future buzzes offline (in `timezone`). `events` are the
  buzzes in the next `hours` (1-168, default 36), with display-ready text.
- With `show_name: false`, every `title` is already replaced by "Appointment", "Task" or "Moment".
- `settings.intensity` (0-100) and `settings.duration_ms` are the person's vibration choice. Watches with amplitude
  control should play one pulse of `duration_ms` at that strength; `pattern` (alternating on/off milliseconds,
  starting with on) is the same feeling for motors that can only switch on and off. `[]` means no vibration.
- Fetch again every 15 minutes or so, and after each buzz. `401` means the watch was removed: forget the token
  and show the pairing screen.

### 4. Unpair (from the watch)

```http
DELETE /api/watch/device
Authorization: Bearer <device token>
```

Answers `204`.

## Webhooks

A webhook channel `POST`s this JSON to its URL when a block starts (and for test buzzes):

```json
{
  "event": "block.start",
  "title": "Focus time",
  "body": "9:00–11:00 AM",
  "show_name": true,
  "at": "2026-12-28T09:00:00-06:00",
  "block": { "id": 7, "kind": "big", "name": "Focus time", "start_min": 540, "duration_min": 120 },
  "vibration": { "intensity": 70, "duration_ms": 600, "pattern": [35, 15, 35, 15, ...] }
}
```

- `event` is `block.start` or `test` (a test has no `block`).
- `title` and `body` follow the **Show activity name** setting, ready to display. `block.name` is always the real
  name, for automations; check `show_name` before you display it.
- Headers: `X-Routine-Event` (the event), `User-Agent: Routine/<version>`, and, when the channel has a signing
  secret, `X-Routine-Signature: sha256=<hex>`: the HMAC-SHA256 of the raw body with that secret.

Check the signature before trusting a request, for example in Python:

```python
import hashlib, hmac

def valid(body: bytes, header: str, secret: str) -> bool:
    want = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, header or "")
```

Any `2xx` answer counts as delivered. Routine waits up to 20 seconds and does not retry; the last error shows
in Settings.

## Export format

`GET /api/export` downloads the routine; `POST /api/import` loads one.

```json
{
  "app": "routine", "version": 1, "exported_at": "2026-12-27T19:00:00Z",
  "timezone": "America/Chicago",
  "settings": { "vibe_intensity": 70, "vibe_duration_ms": 600, "show_name": true },
  "blocks": [ { "kind": "moment", "title": "Wake up", "start_min": 390, "duration_min": 0, "days": 127, "notify": true } ]
}
```

On import, add `"mode": "merge"` to add the blocks to the current routine; the default (`"replace"`) replaces it.
`settings` are applied when present; the account keeps its own time zone. Block `id`s in the file are ignored,
a block without `days` repeats every day, and blocks that don't make sense are skipped. The answer is
`{"imported": 7, "skipped": 0}`.
