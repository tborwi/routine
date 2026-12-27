// Package store keeps everything Routine knows in one SQLite file.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no cgo
)

// ErrNotFound is returned when a row does not exist (or belongs to someone else).
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique value (username, identity) is taken.
var ErrConflict = errors.New("already exists")

// Store wraps the database. It uses a single connection: callers never hold a
// result set open while running another query.
type Store struct{ db *sql.DB }

// Open opens (and creates or upgrades) the database at path.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

// ---------------------------------------------------------------- users

// User is an account and its watch settings.
type User struct {
	ID            int64
	Name          string
	Email         string
	Username      string // empty when the account has no local login
	PasswordHash  string
	Timezone      string
	TZAuto        bool
	Clock         string // "24" or "12"
	VibeIntensity int    // 0..100
	VibeDuration  int    // milliseconds
	ShowName      bool
	Rev           int64 // bumped on every routine or settings change
	CreatedAt     int64
}

const userCols = `id, name, email, COALESCE(username, ''), COALESCE(password_hash, ''), timezone,
	tz_auto, clock, vibe_intensity, vibe_duration_ms, show_name, rev, created_at`

func scanUser(r scanner) (*User, error) {
	u := &User{}
	err := r.Scan(&u.ID, &u.Name, &u.Email, &u.Username, &u.PasswordHash, &u.Timezone,
		&u.TZAuto, &u.Clock, &u.VibeIntensity, &u.VibeDuration, &u.ShowName, &u.Rev, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// CreateUser inserts u and sets u.ID.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO users
		(name, email, username, password_hash, timezone, tz_auto, clock, vibe_intensity, vibe_duration_ms, show_name, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Name, u.Email, nullable(u.Username), nullable(u.PasswordHash), u.Timezone, u.TZAuto, u.Clock,
		u.VibeIntensity, u.VibeDuration, u.ShowName, u.CreatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	u.ID, err = res.LastInsertId()
	return err
}

// GetUser loads one user.
func (s *Store) GetUser(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", id))
}

// UserByUsername loads the user with this local username (case-insensitive).
func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE username = ?", username))
}

// ListUsers returns every user (for the admin CLI).
func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+" FROM users ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser saves every editable field of u and bumps its revision.
func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET name = ?, email = ?, username = ?, password_hash = ?,
		timezone = ?, tz_auto = ?, clock = ?, vibe_intensity = ?, vibe_duration_ms = ?, show_name = ?, rev = rev + 1
		WHERE id = ?`,
		u.Name, u.Email, nullable(u.Username), nullable(u.PasswordHash), u.Timezone, u.TZAuto, u.Clock,
		u.VibeIntensity, u.VibeDuration, u.ShowName, u.ID)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// DeleteUser removes a user and, through foreign keys, everything they own.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id))
}

// CountUsers returns how many accounts exist.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n)
	return n, err
}

func (s *Store) bumpRev(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE users SET rev = rev + 1 WHERE id = ?", userID)
	return err
}

// ---------------------------------------------------------------- identities

// Identity links an account at an identity provider to a user.
type Identity struct {
	Provider  string `json:"provider"`
	Subject   string `json:"subject"`
	UserID    int64  `json:"-"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
}

// FindIdentity returns the identity for provider+subject.
func (s *Store) FindIdentity(ctx context.Context, provider, subject string) (*Identity, error) {
	i := &Identity{}
	err := s.db.QueryRowContext(ctx, `SELECT provider, subject, user_id, email, name, created_at
		FROM identities WHERE provider = ? AND subject = ?`, provider, subject).
		Scan(&i.Provider, &i.Subject, &i.UserID, &i.Email, &i.Name, &i.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return i, err
}

// AddIdentity links a new identity.
func (s *Store) AddIdentity(ctx context.Context, i *Identity) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO identities (provider, subject, user_id, email, name, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, i.Provider, i.Subject, i.UserID, i.Email, i.Name, i.CreatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// ListIdentities returns a user's linked identities.
func (s *Store) ListIdentities(ctx context.Context, userID int64) ([]Identity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, subject, user_id, email, name, created_at
		FROM identities WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Identity{}
	for rows.Next() {
		var i Identity
		if err := rows.Scan(&i.Provider, &i.Subject, &i.UserID, &i.Email, &i.Name, &i.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// DeleteIdentity unlinks one identity of a user.
func (s *Store) DeleteIdentity(ctx context.Context, userID int64, provider, subject string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM identities WHERE user_id = ? AND provider = ? AND subject = ?",
		userID, provider, subject))
}

// ---------------------------------------------------------------- sessions

// CreateSession stores a login session by the hash of its token.
func (s *Store) CreateSession(ctx context.Context, hash []byte, userID, now, expires int64) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		hash, userID, now, expires)
	return err
}

// SessionUser returns the user of a live session and when it expires.
func (s *Store) SessionUser(ctx context.Context, hash []byte, now int64) (*User, int64, error) {
	var uid, exp int64
	err := s.db.QueryRowContext(ctx, "SELECT user_id, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ?",
		hash, now).Scan(&uid, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	u, err := s.GetUser(ctx, uid)
	return u, exp, err
}

// ExtendSession moves a session's expiry.
func (s *Store) ExtendSession(ctx context.Context, hash []byte, expires int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE sessions SET expires_at = ? WHERE token_hash = ?", expires, hash)
	return err
}

// DeleteSession ends one session.
func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hash)
	return err
}

// DeleteUserSessions ends every session of a user except keep (may be nil).
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND token_hash IS NOT ?", userID, keep)
	return err
}

// ---------------------------------------------------------------- blocks

// Block is one item of a routine: big (appointment), small (task) or moment
// (an instant). StartMin is minutes after local midnight; Days is a bit mask,
// bit 0 = Sunday ... bit 6 = Saturday.
type Block struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"-"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	StartMin    int    `json:"start_min"`
	DurationMin int    `json:"duration_min"`
	Days        int    `json:"days"`
	Notify      bool   `json:"notify"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

const blockCols = "id, user_id, kind, title, start_min, duration_min, days, notify, created_at, updated_at"

func scanBlock(r scanner) (Block, error) {
	var b Block
	err := r.Scan(&b.ID, &b.UserID, &b.Kind, &b.Title, &b.StartMin, &b.DurationMin, &b.Days, &b.Notify,
		&b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *Store) queryBlocks(ctx context.Context, q string, args ...any) ([]Block, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Block{}
	for rows.Next() {
		b, err := scanBlock(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListBlocks returns a user's whole routine, earliest first.
func (s *Store) ListBlocks(ctx context.Context, userID int64) ([]Block, error) {
	return s.queryBlocks(ctx, "SELECT "+blockCols+" FROM blocks WHERE user_id = ? ORDER BY start_min, id", userID)
}

// CountBlocks returns how many blocks a user has.
func (s *Store) CountBlocks(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM blocks WHERE user_id = ?", userID).Scan(&n)
	return n, err
}

// GetBlock loads one block of a user.
func (s *Store) GetBlock(ctx context.Context, userID, id int64) (Block, error) {
	return scanBlock(s.db.QueryRowContext(ctx, "SELECT "+blockCols+" FROM blocks WHERE id = ? AND user_id = ?", id, userID))
}

// CreateBlock inserts b and sets its ID.
func (s *Store) CreateBlock(ctx context.Context, b *Block) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO blocks
		(user_id, kind, title, start_min, duration_min, days, notify, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.UserID, b.Kind, b.Title, b.StartMin, b.DurationMin, b.Days, b.Notify, b.CreatedAt, b.UpdatedAt)
	if err != nil {
		return err
	}
	if b.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return s.bumpRev(ctx, b.UserID)
}

// UpdateBlock saves b (matched by ID and owner).
func (s *Store) UpdateBlock(ctx context.Context, b *Block) error {
	err := affected(s.db.ExecContext(ctx, `UPDATE blocks SET kind = ?, title = ?, start_min = ?, duration_min = ?,
		days = ?, notify = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		b.Kind, b.Title, b.StartMin, b.DurationMin, b.Days, b.Notify, b.UpdatedAt, b.ID, b.UserID))
	if err != nil {
		return err
	}
	return s.bumpRev(ctx, b.UserID)
}

// DeleteBlock removes one block of a user.
func (s *Store) DeleteBlock(ctx context.Context, userID, id int64) error {
	if err := affected(s.db.ExecContext(ctx, "DELETE FROM blocks WHERE id = ? AND user_id = ?", id, userID)); err != nil {
		return err
	}
	return s.bumpRev(ctx, userID)
}

// ImportBlocks adds blocks to a user's routine, first removing every existing
// block when replace is true. It runs in one transaction.
func (s *Store) ImportBlocks(ctx context.Context, userID int64, blocks []Block, replace bool, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if replace {
		if _, err := tx.ExecContext(ctx, "DELETE FROM blocks WHERE user_id = ?", userID); err != nil {
			return err
		}
	}
	for _, b := range blocks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO blocks
			(user_id, kind, title, start_min, duration_min, days, notify, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			userID, b.Kind, b.Title, b.StartMin, b.DurationMin, b.Days, b.Notify, now, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET rev = rev + 1 WHERE id = ?", userID); err != nil {
		return err
	}
	return tx.Commit()
}

// Timezones lists every time zone some user is in.
func (s *Store) Timezones(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT timezone FROM users")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tz string
		if err := rows.Scan(&tz); err != nil {
			return nil, err
		}
		out = append(out, tz)
	}
	return out, rows.Err()
}

// DueBlocks returns blocks with notifications on, owned by users in time zone
// tz, that start between from and to (minutes after midnight, inclusive) on a
// day whose bit is dayBit.
func (s *Store) DueBlocks(ctx context.Context, tz string, from, to, dayBit int) ([]Block, error) {
	return s.queryBlocks(ctx, `SELECT b.id, b.user_id, b.kind, b.title, b.start_min, b.duration_min, b.days, b.notify,
		b.created_at, b.updated_at FROM blocks b JOIN users u ON u.id = b.user_id
		WHERE u.timezone = ? AND b.notify = 1 AND b.start_min BETWEEN ? AND ? AND (b.days & ?) != 0
		ORDER BY b.user_id, b.start_min`, tz, from, to, dayBit)
}

// MarkFired records that a block's occurrence was handled. It reports false
// when it had been recorded before, so every occurrence fires once.
func (s *Store) MarkFired(ctx context.Context, blockID int64, localDate string, startMin int, at int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO fired (block_id, local_date, start_min, fired_at)
		VALUES (?, ?, ?, ?)`, blockID, localDate, startMin, at)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Prune removes old bookkeeping rows.
func (s *Store) Prune(ctx context.Context, now int64) error {
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{"DELETE FROM fired WHERE fired_at < ?", now - 3*86400},
		{"DELETE FROM sessions WHERE expires_at < ?", now},
		{"DELETE FROM pairings WHERE expires_at < ?", now},
		{"DELETE FROM oauth_flows WHERE created_at < ?", now - 900},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- push subscriptions

// PushSub is one browser's Web Push subscription.
type PushSub struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Endpoint  string `json:"-"`
	P256dh    string `json:"-"`
	Auth      string `json:"-"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"created_at"`
	LastOKAt  int64  `json:"last_ok_at"`
	LastError string `json:"last_error"`
}

// SavePushSub stores a subscription, moving it to userID when the endpoint is
// already known (a browser that switched accounts).
func (s *Store) SavePushSub(ctx context.Context, p *PushSub) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subs (user_id, endpoint, p256dh, auth, label, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (endpoint) DO UPDATE SET user_id = excluded.user_id, p256dh = excluded.p256dh,
		auth = excluded.auth, label = excluded.label`,
		p.UserID, p.Endpoint, p.P256dh, p.Auth, p.Label, p.CreatedAt)
	if err != nil {
		return err
	}
	return s.db.QueryRowContext(ctx, "SELECT id, created_at FROM push_subs WHERE endpoint = ?", p.Endpoint).
		Scan(&p.ID, &p.CreatedAt)
}

// ListPushSubs returns a user's subscriptions.
func (s *Store) ListPushSubs(ctx context.Context, userID int64) ([]PushSub, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, endpoint, p256dh, auth, label, created_at, last_ok_at, last_error
		FROM push_subs WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PushSub{}
	for rows.Next() {
		var p PushSub
		if err := rows.Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &p.CreatedAt,
			&p.LastOKAt, &p.LastError); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePushSub removes a subscription of a user.
func (s *Store) DeletePushSub(ctx context.Context, userID, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM push_subs WHERE id = ? AND user_id = ?", id, userID))
}

// DeletePushEndpoint removes a subscription the push service says is gone.
func (s *Store) DeletePushEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM push_subs WHERE endpoint = ?", endpoint)
	return err
}

// PushResult records the outcome of the last delivery to a subscription.
func (s *Store) PushResult(ctx context.Context, id, at int64, errText string) error {
	if errText == "" {
		_, err := s.db.ExecContext(ctx, "UPDATE push_subs SET last_ok_at = ?, last_error = '' WHERE id = ?", at, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "UPDATE push_subs SET last_error = ? WHERE id = ?", errText, id)
	return err
}

// ---------------------------------------------------------------- channels

// Channel is a delivery target such as ntfy, Pushover, Gotify or a webhook.
type Channel struct {
	ID        int64             `json:"id"`
	UserID    int64             `json:"-"`
	Type      string            `json:"type"`
	Label     string            `json:"label"`
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	CreatedAt int64             `json:"created_at"`
	LastOKAt  int64             `json:"last_ok_at"`
	LastError string            `json:"last_error"`
}

const channelCols = "id, user_id, type, label, config, enabled, created_at, last_ok_at, last_error"

func scanChannel(r scanner) (Channel, error) {
	var c Channel
	var cfg string
	err := r.Scan(&c.ID, &c.UserID, &c.Type, &c.Label, &cfg, &c.Enabled, &c.CreatedAt, &c.LastOKAt, &c.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Config = map[string]string{}
	_ = json.Unmarshal([]byte(cfg), &c.Config)
	return c, nil
}

// ListChannels returns a user's channels.
func (s *Store) ListChannels(ctx context.Context, userID int64) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+channelCols+" FROM channels WHERE user_id = ? ORDER BY id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetChannel loads one channel of a user.
func (s *Store) GetChannel(ctx context.Context, userID, id int64) (Channel, error) {
	return scanChannel(s.db.QueryRowContext(ctx, "SELECT "+channelCols+" FROM channels WHERE id = ? AND user_id = ?",
		id, userID))
}

// CreateChannel inserts c and sets its ID.
func (s *Store) CreateChannel(ctx context.Context, c *Channel) error {
	cfg, _ := json.Marshal(c.Config)
	res, err := s.db.ExecContext(ctx, `INSERT INTO channels (user_id, type, label, config, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, c.UserID, c.Type, c.Label, string(cfg), c.Enabled, c.CreatedAt)
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	return err
}

// UpdateChannel saves label, config and enabled of c.
func (s *Store) UpdateChannel(ctx context.Context, c *Channel) error {
	cfg, _ := json.Marshal(c.Config)
	return affected(s.db.ExecContext(ctx, "UPDATE channels SET label = ?, config = ?, enabled = ? WHERE id = ? AND user_id = ?",
		c.Label, string(cfg), c.Enabled, c.ID, c.UserID))
}

// DeleteChannel removes a channel of a user.
func (s *Store) DeleteChannel(ctx context.Context, userID, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM channels WHERE id = ? AND user_id = ?", id, userID))
}

// ChannelResult records the outcome of the last delivery to a channel.
func (s *Store) ChannelResult(ctx context.Context, id, at int64, errText string) error {
	if errText == "" {
		_, err := s.db.ExecContext(ctx, "UPDATE channels SET last_ok_at = ?, last_error = '' WHERE id = ?", at, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "UPDATE channels SET last_error = ? WHERE id = ?", errText, id)
	return err
}

// ---------------------------------------------------------------- watch devices and pairing

// Device is a paired watch app.
type Device struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Platform   string `json:"platform"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastSeenAt int64  `json:"last_seen_at"`
}

// CreateDevice stores a paired device by the hash of its token.
func (s *Store) CreateDevice(ctx context.Context, d *Device, tokenHash []byte) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO devices (user_id, platform, name, token_hash, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)`, d.UserID, d.Platform, d.Name, tokenHash, d.CreatedAt, d.LastSeenAt)
	if err != nil {
		return err
	}
	d.ID, err = res.LastInsertId()
	return err
}

// DeviceByToken finds the device that owns a token hash.
func (s *Store) DeviceByToken(ctx context.Context, tokenHash []byte) (*Device, error) {
	d := &Device{}
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, platform, name, created_at, last_seen_at
		FROM devices WHERE token_hash = ?`, tokenHash).
		Scan(&d.ID, &d.UserID, &d.Platform, &d.Name, &d.CreatedAt, &d.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// TouchDevice records that a device synced.
func (s *Store) TouchDevice(ctx context.Context, id, at int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE devices SET last_seen_at = ? WHERE id = ?", at, id)
	return err
}

// ListDevices returns a user's paired watches.
func (s *Store) ListDevices(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, platform, name, created_at, last_seen_at
		FROM devices WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.UserID, &d.Platform, &d.Name, &d.CreatedAt, &d.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDevice unpairs a watch.
func (s *Store) DeleteDevice(ctx context.Context, userID, id int64) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM devices WHERE id = ? AND user_id = ?", id, userID))
}

// Pairing is a watch waiting for its code to be entered on the phone.
type Pairing struct {
	Code      string
	PollHash  []byte
	Platform  string
	Name      string
	UserID    int64 // 0 until approved
	CreatedAt int64
	ExpiresAt int64
}

// CreatePairing stores a new pairing request.
func (s *Store) CreatePairing(ctx context.Context, p *Pairing) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pairings (code, poll_hash, platform, name, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`, p.Code, p.PollHash, p.Platform, p.Name, p.CreatedAt, p.ExpiresAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

func scanPairing(r scanner) (*Pairing, error) {
	p := &Pairing{}
	var uid sql.NullInt64
	err := r.Scan(&p.Code, &p.PollHash, &p.Platform, &p.Name, &uid, &p.CreatedAt, &p.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	p.UserID = uid.Int64
	return p, err
}

// ApprovePairing gives a waiting, unexpired pairing to userID.
func (s *Store) ApprovePairing(ctx context.Context, code string, userID, now int64) (*Pairing, error) {
	if err := affected(s.db.ExecContext(ctx, `UPDATE pairings SET user_id = ?
		WHERE code = ? AND user_id IS NULL AND expires_at > ?`, userID, code, now)); err != nil {
		return nil, err
	}
	return scanPairing(s.db.QueryRowContext(ctx, `SELECT code, poll_hash, platform, name, user_id, created_at, expires_at
		FROM pairings WHERE code = ?`, code))
}

// PairingByPoll finds an unexpired pairing by the hash of its poll secret.
func (s *Store) PairingByPoll(ctx context.Context, pollHash []byte, now int64) (*Pairing, error) {
	return scanPairing(s.db.QueryRowContext(ctx, `SELECT code, poll_hash, platform, name, user_id, created_at, expires_at
		FROM pairings WHERE poll_hash = ? AND expires_at > ?`, pollHash, now))
}

// FinishPairing turns an approved pairing into a device in one transaction.
func (s *Store) FinishPairing(ctx context.Context, p *Pairing, tokenHash []byte, now int64) (*Device, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, "DELETE FROM pairings WHERE code = ? AND user_id = ?", p.Code, p.UserID)); err != nil {
		return nil, err
	}
	d := &Device{UserID: p.UserID, Platform: p.Platform, Name: p.Name, CreatedAt: now, LastSeenAt: now}
	res, err := tx.ExecContext(ctx, `INSERT INTO devices (user_id, platform, name, token_hash, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)`, d.UserID, d.Platform, d.Name, tokenHash, now, now)
	if err != nil {
		return nil, err
	}
	if d.ID, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	return d, tx.Commit()
}

// ---------------------------------------------------------------- oauth flows

// Flow is a sign-in in progress at an identity provider, keyed by a secret
// kept in the browser's cookie.
type Flow struct {
	BrowserHash []byte
	State       string
	Provider    string
	Session     string
	LinkUserID  int64
	CreatedAt   int64
}

// SaveFlow stores a flow, replacing an older one from the same browser.
func (s *Store) SaveFlow(ctx context.Context, f *Flow) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO oauth_flows
		(browser_hash, state, provider, session, link_user_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		f.BrowserHash, f.State, f.Provider, f.Session, f.LinkUserID, f.CreatedAt)
	return err
}

// TakeFlow returns and deletes the flow of a browser.
func (s *Store) TakeFlow(ctx context.Context, browserHash []byte) (*Flow, error) {
	f := &Flow{}
	err := s.db.QueryRowContext(ctx, `DELETE FROM oauth_flows WHERE browser_hash = ?
		RETURNING browser_hash, state, provider, session, link_user_id, created_at`, browserHash).
		Scan(&f.BrowserHash, &f.State, &f.Provider, &f.Session, &f.LinkUserID, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

// ---------------------------------------------------------------- key/value

// GetKV reads a server setting ("" when unset).
func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM kv WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetKV writes a server setting.
func (s *Store) SetKV(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO kv (key, value) VALUES (?, ?)", key, value)
	return err
}
