package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/alperb/daemontty/internal/secrets"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	box, err := secrets.NewBox(bytes.Repeat([]byte{1}, secrets.LENGTH_KEY_BYTES))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(t.TempDir(), "t.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mkApp(t *testing.T, s *Store, name string) App {
	t.Helper()
	a, err := s.CreateApp(context.Background(), App{Name: name, Domain: name + ".example.com", Port: 8080})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAppCRUDAndUniqueness(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a := mkApp(t, s, "web")
	if _, err := s.CreateApp(ctx, App{Name: "web", Domain: "other.example.com", Port: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := s.CreateApp(ctx, App{Name: "web2", Domain: "web.example.com", Port: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate domain: %v", err)
	}
	a.Port, a.HealthPath = 3000, "/healthz"
	a, err := s.UpdateApp(ctx, a)
	if err != nil || a.Port != 3000 || a.HealthPath != "/healthz" {
		t.Fatalf("update: %+v %v", a, err)
	}
	if err := s.DeleteApp(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppByName(ctx, "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestEnvEncryptedAtRest(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a := mkApp(t, s, "web")
	want := map[string]string{"DATABASE_URL": "postgres://u:hunter2@db/x", "EMPTY": ""}
	if err := s.ReplaceEnv(ctx, a.ID, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Env(ctx, a.ID)
	if err != nil || len(got) != 2 || got["DATABASE_URL"] != want["DATABASE_URL"] || got["EMPTY"] != "" {
		t.Fatalf("env = %v, %v", got, err)
	}
	var raw []byte
	if err := s.db.QueryRow(`SELECT value FROM env_vars WHERE key = 'DATABASE_URL'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("hunter2")) {
		t.Fatal("env value stored in plaintext")
	}
	if err := s.ReplaceEnv(ctx, a.ID, map[string]string{"ONLY": "1"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Env(ctx, a.ID)
	if len(got) != 1 || got["ONLY"] != "1" {
		t.Fatalf("after replace: %v", got)
	}
}

func TestEnvCiphertextBoundToApp(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a, b := mkApp(t, s, "a"), mkApp(t, s, "b")
	if err := s.ReplaceEnv(ctx, a.ID, map[string]string{"SECRET": "x"}); err != nil {
		t.Fatal(err)
	}
	// An attacker with DB write access copies a's ciphertext into b's row.
	if _, err := s.db.Exec(`INSERT INTO env_vars (app_id, key, value) SELECT ?, key, value FROM env_vars WHERE app_id = ?`, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Env(ctx, b.ID); err == nil {
		t.Fatal("swapped ciphertext decrypted under another app")
	}
}

func TestTokens(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a := mkApp(t, s, "a")
	b := mkApp(t, s, "b")
	plain, hash := secrets.NewToken(secrets.PREFIX_TOKEN)
	tok, err := s.CreateToken(ctx, a.ID, "gitlab", hash)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.TokenByHash(ctx, secrets.HashToken(plain))
	if err != nil || got.AppID != a.ID {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	if err := s.RevokeToken(ctx, b.ID, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-app revoke: %v", err)
	}
	if err := s.RevokeToken(ctx, a.ID, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TokenByHash(ctx, hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token still valid: %v", err)
	}
	list, _ := s.ListTokens(ctx, a.ID)
	if len(list) != 1 || list[0].RevokedAt == nil || list[0].LastUsedAt == nil {
		t.Fatalf("list: %+v", list)
	}
}

func TestDeploysAndOverrideEncryption(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a := mkApp(t, s, "a")
	d, err := s.CreateDeploy(ctx, Deploy{AppID: a.ID, Image: "nginx:1", Trigger: "api", EnvOverride: map[string]string{"K": "topsecret"}})
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	s.db.QueryRow(`SELECT env_override FROM deploys WHERE id = ?`, d.ID).Scan(&raw)
	if bytes.Contains(raw, []byte("topsecret")) {
		t.Fatal("override stored in plaintext")
	}
	if err := s.FinishDeploy(ctx, d.ID, StatusSucceeded, "", "log line"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCurrentDeploy(ctx, a.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.DeployByID(ctx, a.ID, d.ID)
	if err != nil || got.EnvOverride["K"] != "topsecret" || got.Log != "log line" || got.FinishedAt == nil {
		t.Fatalf("deploy: %+v %v", got, err)
	}
	if _, err := s.DeployByID(ctx, a.ID+1, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deploy visible under another app")
	}
	// Deleting the app cascades deploys even though apps.current_deploy_id points at one.
	if err := s.DeleteApp(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM deploys`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d deploys left after app delete", n)
	}
}

func TestRollbackRecords(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	a := mkApp(t, s, "a")
	d1, _ := s.CreateDeploy(ctx, Deploy{AppID: a.ID, Image: "img:1", Trigger: "api"})
	s.SetDeployImageID(ctx, d1.ID, "sha256:one")
	if err := s.SetDeployEnvSnapshot(ctx, a.ID, d1.ID, map[string]string{"DB_URL": "postgres://u:hunter2@db"}); err != nil {
		t.Fatal(err)
	}
	s.FinishDeploy(ctx, d1.ID, StatusSucceeded, "", "")
	d2, _ := s.CreateDeploy(ctx, Deploy{AppID: a.ID, Image: "img:2", Trigger: "api"})
	s.FinishDeploy(ctx, d2.ID, StatusFailed, "boom", "")
	d3, _ := s.CreateDeploy(ctx, Deploy{AppID: a.ID, Image: "img:1", ImageID: "sha256:one", RollbackOf: &d1.ID, Trigger: "api"})

	prev, err := s.PreviousLiveDeploy(ctx, a.ID, d3.ID)
	if err != nil || prev.ID != d1.ID || prev.ImageID != "sha256:one" || prev.EnvSnapshot["DB_URL"] != "postgres://u:hunter2@db" {
		t.Fatalf("previous live = %+v, %v", prev, err)
	}
	if _, err := s.PreviousLiveDeploy(ctx, a.ID, d1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing before d1: %v", err)
	}
	got, _ := s.DeployByID(ctx, a.ID, d3.ID)
	if got.RollbackOf == nil || *got.RollbackOf != d1.ID || got.ImageID != "sha256:one" {
		t.Fatalf("rollback deploy = %+v", got)
	}

	var raw []byte
	s.db.QueryRow(`SELECT env_snapshot FROM deploys WHERE id = ?`, d1.ID).Scan(&raw)
	if bytes.Contains(raw, []byte("hunter2")) {
		t.Fatal("env snapshot stored in plaintext")
	}
	b := mkApp(t, s, "b")
	if _, err := s.db.Exec(`UPDATE deploys SET app_id = ? WHERE id = ?`, b.ID, d1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeployByID(ctx, b.ID, d1.ID); err == nil {
		t.Fatal("snapshot decrypted after being moved to another app")
	}
}

func TestSessionsAndPasswordReset(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	if _, err := s.AdminPasswordHash(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("expected no admin yet")
	}
	s.SetAdminPassword(ctx, "h1")
	s.CreateSession(ctx, "sess", time.Hour)
	if ok, _ := s.ValidSession(ctx, "sess"); !ok {
		t.Fatal("session invalid")
	}
	s.SetAdminPassword(ctx, "h2")
	if ok, _ := s.ValidSession(ctx, "sess"); ok {
		t.Fatal("password change must end sessions")
	}
	s.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	s.CreateSession(ctx, "old", time.Hour)
	s.now = time.Now
	if ok, _ := s.ValidSession(ctx, "old"); ok {
		t.Fatal("expired session valid")
	}
}

func TestReopenKeepsData(t *testing.T) {
	box, _ := secrets.NewBox(bytes.Repeat([]byte{1}, secrets.LENGTH_KEY_BYTES))
	path := filepath.Join(t.TempDir(), "r.db")
	s1, err := Open(path, box)
	if err != nil {
		t.Fatal(err)
	}
	mkApp(t, s1, "web")
	s1.Close()
	s2, err := Open(path, box)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := s2.AppByName(context.Background(), "web"); err != nil {
		t.Fatalf("after reopen: %v", err)
	}
}
