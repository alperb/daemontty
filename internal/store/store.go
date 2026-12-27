// Package store persists DaemonTTY state in SQLite: the admin credential,
// sessions, apps, encrypted env vars, deploy tokens and deploy history.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alperb/daemontty/internal/secrets"

	_ "modernc.org/sqlite" // pure-Go SQLite driver: keeps the binary static (no cgo)
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

type Store struct {
	db  *sql.DB
	box *secrets.Box
	now func() time.Time
}

// Open opens (and migrates) the database at path. box encrypts secrets at rest.
func Open(path string, box *secrets.Box) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One writer at a time is how SQLite works anyway; a single connection
	// removes SQLITE_BUSY surprises for this low-traffic daemon.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, box: box, now: time.Now}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	// 1: initial schema
	`
CREATE TABLE admin (
	id            INTEGER PRIMARY KEY CHECK (id = 1),
	password_hash TEXT    NOT NULL,
	updated_at    INTEGER NOT NULL
);
CREATE TABLE sessions (
	token_hash TEXT    PRIMARY KEY,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE apps (
	id                INTEGER PRIMARY KEY,
	name              TEXT    NOT NULL UNIQUE,
	domain            TEXT    NOT NULL UNIQUE,
	port              INTEGER NOT NULL,
	health_path       TEXT    NOT NULL DEFAULT '',
	registry_user     TEXT    NOT NULL DEFAULT '',
	registry_pass     BLOB,
	current_deploy_id INTEGER REFERENCES deploys(id) ON DELETE SET NULL,
	created_at        INTEGER NOT NULL,
	updated_at        INTEGER NOT NULL
);
CREATE TABLE env_vars (
	app_id INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	key    TEXT    NOT NULL,
	value  BLOB    NOT NULL,
	PRIMARY KEY (app_id, key)
);
CREATE TABLE tokens (
	id           INTEGER PRIMARY KEY,
	app_id       INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	name         TEXT    NOT NULL,
	token_hash   TEXT    NOT NULL UNIQUE,
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER,
	revoked_at   INTEGER
);
CREATE TABLE deploys (
	id           INTEGER PRIMARY KEY,
	app_id       INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	image        TEXT    NOT NULL,
	env_override BLOB,
	status       TEXT    NOT NULL,
	trigger      TEXT    NOT NULL,
	token_id     INTEGER REFERENCES tokens(id) ON DELETE SET NULL,
	container_id TEXT    NOT NULL DEFAULT '',
	error        TEXT    NOT NULL DEFAULT '',
	log          TEXT    NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	finished_at  INTEGER
);
CREATE INDEX deploys_app ON deploys(app_id, id DESC);
`,
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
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
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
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

// ---------------------------------------------------------------- admin

func (s *Store) SetAdminPassword(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO admin (id, password_hash, updated_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET password_hash = excluded.password_hash, updated_at = excluded.updated_at`,
		hash, s.now().Unix())
	if err != nil {
		return err
	}
	// Changing the password logs out every session.
	_, err = s.db.ExecContext(ctx, `DELETE FROM sessions`)
	return err
}

// AdminPasswordHash returns ErrNotFound until set-password has been run.
func (s *Store) AdminPasswordHash(ctx context.Context) (string, error) {
	var h string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM admin WHERE id = 1`).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return h, err
}

// ---------------------------------------------------------------- sessions

func (s *Store) CreateSession(ctx context.Context, tokenHash string, ttl time.Duration) error {
	now := s.now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		tokenHash, now.Unix(), now.Add(ttl).Unix())
	return err
}

func (s *Store) ValidSession(ctx context.Context, tokenHash string) (bool, error) {
	var exp int64
	err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM sessions WHERE token_hash = ?`, tokenHash).Scan(&exp)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.now().Unix() < exp, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) PruneSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Unix())
	return err
}

// ---------------------------------------------------------------- apps

type App struct {
	ID              int64     `json:"-"`
	Name            string    `json:"name"`
	Domain          string    `json:"domain"`
	Port            int       `json:"port"`
	HealthPath      string    `json:"health_path"`
	RegistryUser    string    `json:"registry_user,omitempty"`
	HasRegistryPass bool      `json:"has_registry_password"`
	CurrentDeployID *int64    `json:"current_deploy_id"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

const appCols = `id, name, domain, port, health_path, registry_user, registry_pass IS NOT NULL, current_deploy_id, created_at, updated_at`

func scanApp(row interface{ Scan(...any) error }) (App, error) {
	var a App
	var cur sql.NullInt64
	var created, updated int64
	err := row.Scan(&a.ID, &a.Name, &a.Domain, &a.Port, &a.HealthPath, &a.RegistryUser, &a.HasRegistryPass, &cur, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if cur.Valid {
		a.CurrentDeployID = &cur.Int64
	}
	a.CreatedAt, a.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return a, err
}

func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO apps (name, domain, port, health_path, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		a.Name, a.Domain, a.Port, a.HealthPath, now, now)
	if isUnique(err) {
		return App{}, ErrConflict
	}
	if err != nil {
		return App{}, err
	}
	id, _ := res.LastInsertId()
	return s.appBy(ctx, "id", id)
}

func (s *Store) appBy(ctx context.Context, col string, v any) (App, error) {
	return scanApp(s.db.QueryRowContext(ctx, `SELECT `+appCols+` FROM apps WHERE `+col+` = ?`, v))
}

func (s *Store) AppByName(ctx context.Context, name string) (App, error) {
	return s.appBy(ctx, "name", name)
}
func (s *Store) AppByID(ctx context.Context, id int64) (App, error) { return s.appBy(ctx, "id", id) }

func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+appCols+` FROM apps ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, a)
	}
	return apps, rows.Err()
}

// UpdateApp updates the mutable settings (domain, port, health path).
func (s *Store) UpdateApp(ctx context.Context, a App) (App, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE apps SET domain = ?, port = ?, health_path = ?, updated_at = ? WHERE id = ?`,
		a.Domain, a.Port, a.HealthPath, s.now().Unix(), a.ID)
	if isUnique(err) {
		return App{}, ErrConflict
	}
	if err != nil {
		return App{}, err
	}
	return s.AppByID(ctx, a.ID)
}

func (s *Store) DeleteApp(ctx context.Context, id int64) error {
	// current_deploy_id references deploys, which cascade from apps; clear it
	// first so the delete order inside SQLite does not matter.
	if _, err := s.db.ExecContext(ctx, `UPDATE apps SET current_deploy_id = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id)
	return err
}

func (s *Store) SetCurrentDeploy(ctx context.Context, appID, deployID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE apps SET current_deploy_id = ?, updated_at = ? WHERE id = ?`, deployID, s.now().Unix(), appID)
	return err
}

func registryAAD(appID int64) []byte { return fmt.Appendf(nil, "registry:%d", appID) }

// SetRegistryAuth stores pull credentials for the app; empty user clears them.
func (s *Store) SetRegistryAuth(ctx context.Context, appID int64, user, pass string) error {
	if user == "" {
		_, err := s.db.ExecContext(ctx, `UPDATE apps SET registry_user = '', registry_pass = NULL, updated_at = ? WHERE id = ?`, s.now().Unix(), appID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE apps SET registry_user = ?, registry_pass = ?, updated_at = ? WHERE id = ?`,
		user, s.box.Seal([]byte(pass), registryAAD(appID)), s.now().Unix(), appID)
	return err
}

// RegistryAuth returns decrypted pull credentials ("" user = none configured).
func (s *Store) RegistryAuth(ctx context.Context, appID int64) (user, pass string, err error) {
	var blob []byte
	err = s.db.QueryRowContext(ctx, `SELECT registry_user, registry_pass FROM apps WHERE id = ?`, appID).Scan(&user, &blob)
	if err != nil || user == "" {
		return "", "", err
	}
	p, err := s.box.Open(blob, registryAAD(appID))
	return user, string(p), err
}

// ---------------------------------------------------------------- env vars

func envAAD(appID int64, key string) []byte { return fmt.Appendf(nil, "env:%d:%s", appID, key) }

// ReplaceEnv atomically replaces the app's env vars with vars.
func (s *Store) ReplaceEnv(ctx context.Context, appID int64, vars map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM env_vars WHERE app_id = ?`, appID); err != nil {
		return err
	}
	for k, v := range vars {
		if _, err := tx.ExecContext(ctx, `INSERT INTO env_vars (app_id, key, value) VALUES (?, ?, ?)`,
			appID, k, s.box.Seal([]byte(v), envAAD(appID, k))); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE apps SET updated_at = ? WHERE id = ?`, s.now().Unix(), appID); err != nil {
		return err
	}
	return tx.Commit()
}

// Env returns the app's decrypted env vars.
func (s *Store) Env(ctx context.Context, appID int64) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM env_vars WHERE app_id = ?`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k string
		var blob []byte
		if err := rows.Scan(&k, &blob); err != nil {
			return nil, err
		}
		v, err := s.box.Open(blob, envAAD(appID, k))
		if err != nil {
			return nil, fmt.Errorf("decrypt env %s: %w", k, err)
		}
		out[k] = string(v)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- tokens

type Token struct {
	ID         int64      `json:"id"`
	AppID      int64      `json:"-"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

func unixPtr(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.Unix(n.Int64, 0).UTC()
	return &t
}

func (s *Store) CreateToken(ctx context.Context, appID int64, name, hash string) (Token, error) {
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO tokens (app_id, name, token_hash, created_at) VALUES (?, ?, ?, ?)`, appID, name, hash, now)
	if err != nil {
		return Token{}, err
	}
	id, _ := res.LastInsertId()
	return Token{ID: id, AppID: appID, Name: name, CreatedAt: time.Unix(now, 0).UTC()}, nil
}

func (s *Store) ListTokens(ctx context.Context, appID int64) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, app_id, name, created_at, last_used_at, revoked_at FROM tokens WHERE app_id = ? ORDER BY id`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		var created int64
		var used, revoked sql.NullInt64
		if err := rows.Scan(&t.ID, &t.AppID, &t.Name, &created, &used, &revoked); err != nil {
			return nil, err
		}
		t.CreatedAt, t.LastUsedAt, t.RevokedAt = time.Unix(created, 0).UTC(), unixPtr(used), unixPtr(revoked)
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken revokes a token, scoped to its app so one app's token id
// cannot be revoked through another app's URL.
func (s *Store) RevokeToken(ctx context.Context, appID, tokenID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tokens SET revoked_at = ? WHERE id = ? AND app_id = ? AND revoked_at IS NULL`, s.now().Unix(), tokenID, appID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TokenByHash returns the live (non-revoked) token with this hash and marks it used.
func (s *Store) TokenByHash(ctx context.Context, hash string) (Token, error) {
	var t Token
	err := s.db.QueryRowContext(ctx, `SELECT id, app_id, name FROM tokens WHERE token_hash = ? AND revoked_at IS NULL`, hash).Scan(&t.ID, &t.AppID, &t.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE id = ?`, s.now().Unix(), t.ID)
	return t, err
}

// ---------------------------------------------------------------- deploys

type DeployStatus string

const (
	StatusRunning   DeployStatus = "running"
	StatusSucceeded DeployStatus = "succeeded"
	StatusFailed    DeployStatus = "failed"
)

type Deploy struct {
	ID          int64             `json:"id"`
	AppID       int64             `json:"-"`
	Image       string            `json:"image"`
	EnvOverride map[string]string `json:"-"`
	EnvKeys     []string          `json:"env_override_keys,omitempty"`
	Status      DeployStatus      `json:"status"`
	Trigger     string            `json:"trigger"`
	TokenID     *int64            `json:"token_id,omitempty"`
	ContainerID string            `json:"container_id,omitempty"`
	Error       string            `json:"error,omitempty"`
	Log         string            `json:"log,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	FinishedAt  *time.Time        `json:"finished_at"`
}

func deployAAD(appID int64) []byte { return fmt.Appendf(nil, "deploy-env:%d", appID) }

func (s *Store) CreateDeploy(ctx context.Context, d Deploy) (Deploy, error) {
	var blob []byte
	if len(d.EnvOverride) > 0 {
		js, _ := json.Marshal(d.EnvOverride)
		blob = s.box.Seal(js, deployAAD(d.AppID))
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO deploys (app_id, image, env_override, status, trigger, token_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.AppID, d.Image, blob, StatusRunning, d.Trigger, d.TokenID, now)
	if err != nil {
		return Deploy{}, err
	}
	d.ID, _ = res.LastInsertId()
	d.Status = StatusRunning
	d.CreatedAt = time.Unix(now, 0).UTC()
	return d, nil
}

// SetDeployContainer records the container started for a deploy.
func (s *Store) SetDeployContainer(ctx context.Context, id int64, containerID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deploys SET container_id = ? WHERE id = ?`, containerID, id)
	return err
}

// FinishDeploy records the terminal state of a deploy.
func (s *Store) FinishDeploy(ctx context.Context, id int64, status DeployStatus, errMsg, log string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deploys SET status = ?, error = ?, log = ?, finished_at = ? WHERE id = ?`,
		status, errMsg, log, s.now().Unix(), id)
	return err
}

const deployCols = `id, app_id, image, env_override, status, trigger, token_id, container_id, error, log, created_at, finished_at`

func (s *Store) scanDeploy(row interface{ Scan(...any) error }, withLog bool) (Deploy, error) {
	var d Deploy
	var blob []byte
	var tok, fin sql.NullInt64
	var created int64
	err := row.Scan(&d.ID, &d.AppID, &d.Image, &blob, &d.Status, &d.Trigger, &tok, &d.ContainerID, &d.Error, &d.Log, &created, &fin)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if tok.Valid {
		d.TokenID = &tok.Int64
	}
	d.CreatedAt, d.FinishedAt = time.Unix(created, 0).UTC(), unixPtr(fin)
	if !withLog {
		d.Log = ""
	}
	if blob != nil {
		js, err := s.box.Open(blob, deployAAD(d.AppID))
		if err != nil {
			return d, fmt.Errorf("decrypt deploy env: %w", err)
		}
		if err := json.Unmarshal(js, &d.EnvOverride); err != nil {
			return d, err
		}
		for k := range d.EnvOverride {
			d.EnvKeys = append(d.EnvKeys, k)
		}
	}
	return d, nil
}

func (s *Store) DeployByID(ctx context.Context, appID, id int64) (Deploy, error) {
	return s.scanDeploy(s.db.QueryRowContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE id = ? AND app_id = ?`, id, appID), true)
}

func (s *Store) ListDeploys(ctx context.Context, appID int64, limit int) ([]Deploy, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE app_id = ? ORDER BY id DESC LIMIT ?`, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Deploy{}
	for rows.Next() {
		d, err := s.scanDeploy(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkInterruptedDeploys fails deploys left "running" by a daemon crash/restart.
func (s *Store) MarkInterruptedDeploys(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deploys SET status = ?, error = 'interrupted: daemon restarted during deploy', finished_at = ? WHERE status = ?`,
		StatusFailed, s.now().Unix(), StatusRunning)
	return err
}
