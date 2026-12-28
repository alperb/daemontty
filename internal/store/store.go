// Package store is the only boundary to the database: callers see these
// methods and domain types, never the sqlc-generated code in store/db (ADR 0027).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/alperb/daemontty/internal/migrate"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store/db"
	"github.com/alperb/daemontty/migrations"

	_ "modernc.org/sqlite" // cgo-free, keeps the binary static (ADR 0003)
)

const (
	NAME_DRIVER           = "sqlite"
	DURATION_BUSY_TIMEOUT = 5 * time.Second

	ERROR_INTERRUPTED = "interrupted: daemon restarted during deploy"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

type Store struct {
	db  *sql.DB
	q   *db.Queries
	box *secrets.Box
	now func() time.Time
}

func Open(path string, box *secrets.Box) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)",
		path, DURATION_BUSY_TIMEOUT.Milliseconds())
	conn, err := sql.Open(NAME_DRIVER, dsn)
	if err != nil {
		return nil, err
	}
	// One writer at a time is how SQLite works anyway; a single connection
	// removes SQLITE_BUSY surprises for this low-traffic daemon.
	conn.SetMaxOpenConns(1)
	if _, err := migrate.Apply(context.Background(), conn, migrations.FS); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: conn, q: db.New(conn), box: box, now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) unix() int64 { return s.now().Unix() }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func nullInt(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func intPtr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

func timeOf(unix int64) time.Time { return time.Unix(unix, 0).UTC() }

func timePtr(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := timeOf(n.Int64)
	return &t
}

func (s *Store) SetAdminPassword(ctx context.Context, hash string) error {
	if err := s.q.UpsertAdminPassword(ctx, db.UpsertAdminPasswordParams{PasswordHash: hash, UpdatedAt: s.unix()}); err != nil {
		return err
	}
	// Changing the password logs out every session.
	return s.q.DeleteAllSessions(ctx)
}

// Returns ErrNotFound until set-password has been run.
func (s *Store) AdminPasswordHash(ctx context.Context) (string, error) {
	h, err := s.q.AdminPasswordHash(ctx)
	return h, notFound(err)
}

func (s *Store) CreateSession(ctx context.Context, tokenHash string, ttl time.Duration) error {
	now := s.now()
	return s.q.CreateSession(ctx, db.CreateSessionParams{TokenHash: tokenHash, CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()})
}

func (s *Store) ValidSession(ctx context.Context, tokenHash string) (bool, error) {
	exp, err := s.q.SessionExpiry(ctx, tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.unix() < exp, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	return s.q.DeleteSession(ctx, tokenHash)
}

func (s *Store) PruneSessions(ctx context.Context) error {
	return s.q.PruneSessions(ctx, s.unix())
}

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

func appFromRow(r db.App) App {
	return App{
		ID: r.ID, Name: r.Name, Domain: r.Domain, Port: int(r.Port), HealthPath: r.HealthPath,
		RegistryUser: r.RegistryUser, HasRegistryPass: r.RegistryPass != nil,
		CurrentDeployID: intPtr(r.CurrentDeployID), CreatedAt: timeOf(r.CreatedAt), UpdatedAt: timeOf(r.UpdatedAt),
	}
}

func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	id, err := s.q.CreateApp(ctx, db.CreateAppParams{Name: a.Name, Domain: a.Domain, Port: int64(a.Port), HealthPath: a.HealthPath, Now: s.unix()})
	if isUnique(err) {
		return App{}, ErrConflict
	}
	if err != nil {
		return App{}, err
	}
	return s.AppByID(ctx, id)
}

func (s *Store) AppByName(ctx context.Context, name string) (App, error) {
	r, err := s.q.AppByName(ctx, name)
	return appFromRow(r), notFound(err)
}

func (s *Store) AppByID(ctx context.Context, id int64) (App, error) {
	r, err := s.q.AppByID(ctx, id)
	return appFromRow(r), notFound(err)
}

func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.q.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	apps := make([]App, 0, len(rows))
	for _, r := range rows {
		apps = append(apps, appFromRow(r))
	}
	return apps, nil
}

func (s *Store) UpdateApp(ctx context.Context, a App) (App, error) {
	err := s.q.UpdateAppSettings(ctx, db.UpdateAppSettingsParams{
		ID: a.ID, Domain: a.Domain, Port: int64(a.Port), HealthPath: a.HealthPath, UpdatedAt: s.unix(),
	})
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
	if err := s.q.ClearCurrentDeploy(ctx, id); err != nil {
		return err
	}
	return s.q.DeleteApp(ctx, id)
}

func (s *Store) SetCurrentDeploy(ctx context.Context, appID, deployID int64) error {
	return s.q.SetCurrentDeploy(ctx, db.SetCurrentDeployParams{ID: appID, DeployID: nullInt(&deployID), UpdatedAt: s.unix()})
}

func registryAAD(appID int64) []byte { return fmt.Appendf(nil, "registry:%d", appID) }

// An empty user clears the credentials.
func (s *Store) SetRegistryAuth(ctx context.Context, appID int64, user, pass string) error {
	var sealed []byte
	if user != "" {
		sealed = s.box.Seal([]byte(pass), registryAAD(appID))
	}
	return s.q.SetRegistryAuth(ctx, db.SetRegistryAuthParams{ID: appID, RegistryUser: user, RegistryPass: sealed, UpdatedAt: s.unix()})
}

// An empty user means no credentials are configured.
func (s *Store) RegistryAuth(ctx context.Context, appID int64) (user, pass string, err error) {
	r, err := s.q.RegistryAuth(ctx, appID)
	if err != nil || r.RegistryUser == "" {
		return "", "", err
	}
	p, err := s.box.Open(r.RegistryPass, registryAAD(appID))
	return r.RegistryUser, string(p), err
}

func envAAD(appID int64, key string) []byte { return fmt.Appendf(nil, "env:%d:%s", appID, key) }

func (s *Store) ReplaceEnv(ctx context.Context, appID int64, vars map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := q.DeleteEnv(ctx, appID); err != nil {
		return err
	}
	for k, v := range vars {
		if err := q.InsertEnv(ctx, db.InsertEnvParams{AppID: appID, Key: k, Value: s.box.Seal([]byte(v), envAAD(appID, k))}); err != nil {
			return err
		}
	}
	if err := q.TouchApp(ctx, db.TouchAppParams{ID: appID, UpdatedAt: s.unix()}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Env(ctx context.Context, appID int64) (map[string]string, error) {
	rows, err := s.q.ListEnv(ctx, appID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		v, err := s.box.Open(r.Value, envAAD(appID, r.Key))
		if err != nil {
			return nil, fmt.Errorf("decrypt env %s: %w", r.Key, err)
		}
		out[r.Key] = string(v)
	}
	return out, nil
}

type Token struct {
	ID         int64      `json:"id"`
	AppID      int64      `json:"-"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

func tokenFromRow(r db.Token) Token {
	return Token{
		ID: r.ID, AppID: r.AppID, Name: r.Name, CreatedAt: timeOf(r.CreatedAt),
		LastUsedAt: timePtr(r.LastUsedAt), RevokedAt: timePtr(r.RevokedAt),
	}
}

func (s *Store) CreateToken(ctx context.Context, appID int64, name, hash string) (Token, error) {
	now := s.unix()
	id, err := s.q.CreateToken(ctx, db.CreateTokenParams{AppID: appID, Name: name, TokenHash: hash, CreatedAt: now})
	if err != nil {
		return Token{}, err
	}
	return Token{ID: id, AppID: appID, Name: name, CreatedAt: timeOf(now)}, nil
}

func (s *Store) ListTokens(ctx context.Context, appID int64) ([]Token, error) {
	rows, err := s.q.ListTokens(ctx, appID)
	if err != nil {
		return nil, err
	}
	out := make([]Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, tokenFromRow(r))
	}
	return out, nil
}

// Scoped to appID so a token id cannot be revoked through another app's URL.
func (s *Store) RevokeToken(ctx context.Context, appID, tokenID int64) error {
	n, err := s.q.RevokeToken(ctx, db.RevokeTokenParams{ID: tokenID, AppID: appID, RevokedAt: sql.NullInt64{Int64: s.unix(), Valid: true}})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Revoked tokens never match. A match stamps last_used_at.
func (s *Store) TokenByHash(ctx context.Context, hash string) (Token, error) {
	r, err := s.q.LiveTokenByHash(ctx, hash)
	if err != nil {
		return Token{}, notFound(err)
	}
	t := tokenFromRow(r)
	return t, s.q.TouchToken(ctx, db.TouchTokenParams{ID: t.ID, LastUsedAt: sql.NullInt64{Int64: s.unix(), Valid: true}})
}

type DeployStatus string

const (
	StatusRunning   DeployStatus = "running"
	StatusSucceeded DeployStatus = "succeeded"
	StatusFailed    DeployStatus = "failed"
)

type Deploy struct {
	ID    int64  `json:"id"`
	AppID int64  `json:"-"`
	Image string `json:"image"`
	// Docker's content-addressed image ID; tags can move, this cannot (ADR 0028).
	ImageID     string            `json:"image_id,omitempty"`
	RollbackOf  *int64            `json:"rollback_of,omitempty"`
	EnvOverride map[string]string `json:"-"`
	// The exact env the container ran with, so a rollback restores it (ADR 0028).
	EnvSnapshot map[string]string `json:"-"`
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

func deployAAD(appID int64) []byte   { return fmt.Appendf(nil, "deploy-env:%d", appID) }
func snapshotAAD(appID int64) []byte { return fmt.Appendf(nil, "deploy-snapshot:%d", appID) }

func (s *Store) sealMap(m map[string]string, aad []byte) []byte {
	if m == nil {
		return nil
	}
	js, _ := json.Marshal(m)
	return s.box.Seal(js, aad)
}

func (s *Store) openMap(blob, aad []byte) (map[string]string, error) {
	if blob == nil {
		return nil, nil
	}
	js, err := s.box.Open(blob, aad)
	if err != nil {
		return nil, err
	}
	var m map[string]string
	return m, json.Unmarshal(js, &m)
}

func (s *Store) deployFromRow(r db.Deploy, withLog bool) (Deploy, error) {
	d := Deploy{
		ID: r.ID, AppID: r.AppID, Image: r.Image, ImageID: r.ImageID, RollbackOf: intPtr(r.RollbackOf),
		Status: DeployStatus(r.Status), Trigger: r.Trigger,
		TokenID: intPtr(r.TokenID), ContainerID: r.ContainerID, Error: r.Error,
		CreatedAt: timeOf(r.CreatedAt), FinishedAt: timePtr(r.FinishedAt),
	}
	if withLog {
		d.Log = r.Log
	}
	var err error
	if d.EnvOverride, err = s.openMap(r.EnvOverride, deployAAD(r.AppID)); err != nil {
		return d, fmt.Errorf("decrypt deploy env: %w", err)
	}
	if len(d.EnvOverride) > 0 {
		d.EnvKeys = slices.Sorted(maps.Keys(d.EnvOverride))
	}
	if d.EnvSnapshot, err = s.openMap(r.EnvSnapshot, snapshotAAD(r.AppID)); err != nil {
		return d, fmt.Errorf("decrypt deploy env snapshot: %w", err)
	}
	return d, nil
}

func (s *Store) CreateDeploy(ctx context.Context, d Deploy) (Deploy, error) {
	var override []byte
	if len(d.EnvOverride) > 0 {
		override = s.sealMap(d.EnvOverride, deployAAD(d.AppID))
	}
	now := s.unix()
	id, err := s.q.CreateDeploy(ctx, db.CreateDeployParams{
		AppID: d.AppID, Image: d.Image, ImageID: d.ImageID, RollbackOf: nullInt(d.RollbackOf),
		EnvOverride: override, EnvSnapshot: s.sealMap(d.EnvSnapshot, snapshotAAD(d.AppID)),
		Status: string(StatusRunning), Trigger: d.Trigger, TokenID: nullInt(d.TokenID), CreatedAt: now,
	})
	if err != nil {
		return Deploy{}, err
	}
	d.ID, d.Status, d.CreatedAt = id, StatusRunning, timeOf(now)
	return d, nil
}

func (s *Store) SetDeployImageID(ctx context.Context, id int64, imageID string) error {
	return s.q.SetDeployImageID(ctx, db.SetDeployImageIDParams{ID: id, ImageID: imageID})
}

func (s *Store) SetDeployEnvSnapshot(ctx context.Context, appID, id int64, env map[string]string) error {
	return s.q.SetDeployEnvSnapshot(ctx, db.SetDeployEnvSnapshotParams{ID: id, EnvSnapshot: s.sealMap(env, snapshotAAD(appID))})
}

// The last deploy before beforeID that went live, i.e. what was serving
// before it. ErrNotFound if there is none.
func (s *Store) PreviousLiveDeploy(ctx context.Context, appID, beforeID int64) (Deploy, error) {
	r, err := s.q.PreviousLiveDeploy(ctx, db.PreviousLiveDeployParams{AppID: appID, BeforeID: beforeID, SucceededStatus: string(StatusSucceeded)})
	if err != nil {
		return Deploy{}, notFound(err)
	}
	return s.deployFromRow(r, true)
}

func (s *Store) SetDeployContainer(ctx context.Context, id int64, containerID string) error {
	return s.q.SetDeployContainer(ctx, db.SetDeployContainerParams{ID: id, ContainerID: containerID})
}

func (s *Store) FinishDeploy(ctx context.Context, id int64, status DeployStatus, errMsg, log string) error {
	return s.q.FinishDeploy(ctx, db.FinishDeployParams{
		ID: id, Status: string(status), Error: errMsg, Log: log, FinishedAt: sql.NullInt64{Int64: s.unix(), Valid: true},
	})
}

func (s *Store) DeployByID(ctx context.Context, appID, id int64) (Deploy, error) {
	r, err := s.q.DeployByID(ctx, db.DeployByIDParams{ID: id, AppID: appID})
	if err != nil {
		return Deploy{}, notFound(err)
	}
	return s.deployFromRow(r, true)
}

func (s *Store) ListDeploys(ctx context.Context, appID int64, limit int) ([]Deploy, error) {
	rows, err := s.q.ListDeploys(ctx, db.ListDeploysParams{AppID: appID, MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Deploy, 0, len(rows))
	for _, r := range rows {
		d, err := s.deployFromRow(r, false)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Store) MarkInterruptedDeploys(ctx context.Context) error {
	return s.q.FailRunningDeploys(ctx, db.FailRunningDeploysParams{
		FailedStatus: string(StatusFailed), RunningStatus: string(StatusRunning),
		Error: ERROR_INTERRUPTED, FinishedAt: sql.NullInt64{Int64: s.unix(), Valid: true},
	})
}
