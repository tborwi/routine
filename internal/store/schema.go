package store

// migrations run in order; PRAGMA user_version records how many have run.
// Never edit a released migration: append a new one.
var migrations = []string{`
CREATE TABLE users (
  id               INTEGER PRIMARY KEY,
  name             TEXT    NOT NULL DEFAULT '',
  email            TEXT    NOT NULL DEFAULT '',
  username         TEXT    UNIQUE COLLATE NOCASE,
  password_hash    TEXT,
  timezone         TEXT    NOT NULL DEFAULT 'UTC',
  tz_auto          INTEGER NOT NULL DEFAULT 1,
  clock            TEXT    NOT NULL DEFAULT '24',
  vibe_intensity   INTEGER NOT NULL DEFAULT 70,
  vibe_duration_ms INTEGER NOT NULL DEFAULT 600,
  show_name        INTEGER NOT NULL DEFAULT 1,
  rev              INTEGER NOT NULL DEFAULT 0,
  created_at       INTEGER NOT NULL
);
CREATE INDEX users_timezone ON users(timezone);

CREATE TABLE identities (
  provider   TEXT    NOT NULL,
  subject    TEXT    NOT NULL,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email      TEXT    NOT NULL DEFAULT '',
  name       TEXT    NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (provider, subject)
);
CREATE INDEX identities_user ON identities(user_id);

CREATE TABLE sessions (
  token_hash BLOB    PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE blocks (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind         TEXT    NOT NULL CHECK (kind IN ('big', 'small', 'moment')),
  title        TEXT    NOT NULL DEFAULT '',
  start_min    INTEGER NOT NULL CHECK (start_min >= 0 AND start_min < 1440),
  duration_min INTEGER NOT NULL DEFAULT 0 CHECK (duration_min >= 0 AND duration_min <= 1440),
  days         INTEGER NOT NULL DEFAULT 127 CHECK (days >= 0 AND days <= 127),
  notify       INTEGER NOT NULL DEFAULT 1,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);
CREATE INDEX blocks_user ON blocks(user_id);
CREATE INDEX blocks_start ON blocks(start_min);

CREATE TABLE push_subs (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  endpoint   TEXT    NOT NULL UNIQUE,
  p256dh     TEXT    NOT NULL,
  auth       TEXT    NOT NULL,
  label      TEXT    NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  last_ok_at INTEGER NOT NULL DEFAULT 0,
  last_error TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX push_subs_user ON push_subs(user_id);

CREATE TABLE channels (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  type       TEXT    NOT NULL,
  label      TEXT    NOT NULL DEFAULT '',
  config     TEXT    NOT NULL DEFAULT '{}',
  enabled    INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  last_ok_at INTEGER NOT NULL DEFAULT 0,
  last_error TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX channels_user ON channels(user_id);

CREATE TABLE devices (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  platform     TEXT    NOT NULL,
  name         TEXT    NOT NULL DEFAULT '',
  token_hash   BLOB    NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX devices_user ON devices(user_id);

CREATE TABLE pairings (
  code       TEXT    PRIMARY KEY,
  poll_hash  BLOB    NOT NULL UNIQUE,
  platform   TEXT    NOT NULL,
  name       TEXT    NOT NULL DEFAULT '',
  user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);

CREATE TABLE fired (
  block_id   INTEGER NOT NULL REFERENCES blocks(id) ON DELETE CASCADE,
  local_date TEXT    NOT NULL,
  start_min  INTEGER NOT NULL,
  fired_at   INTEGER NOT NULL,
  PRIMARY KEY (block_id, local_date, start_min)
);
CREATE INDEX fired_at ON fired(fired_at);

CREATE TABLE oauth_flows (
  browser_hash BLOB    PRIMARY KEY,
  state        TEXT    NOT NULL,
  provider     TEXT    NOT NULL,
  session      TEXT    NOT NULL,
  link_user_id INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL
);

CREATE TABLE kv (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`}
