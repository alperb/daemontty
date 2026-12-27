package migrate

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"

	"github.com/alperb/daemontty/migrations"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func files(m map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for name, body := range m {
		out[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return out
}

func TestApplyInOrderAndIdempotent(t *testing.T) {
	db, ctx := openDB(t), context.Background()
	fsys := files(map[string]string{
		"0002_add_b.sql":  `ALTER TABLE a ADD COLUMN b TEXT;`,
		"0001_create.sql": `CREATE TABLE a (id INTEGER);`,
	})
	ran, err := Apply(ctx, db, fsys)
	if err != nil || len(ran) != 2 || ran[0].Version != 1 || ran[1].Name != "add_b" {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	ran, err = Apply(ctx, db, fsys)
	if err != nil || len(ran) != 0 {
		t.Fatalf("second run: ran=%v err=%v", ran, err)
	}
	fsys["0003_add_c.sql"] = &fstest.MapFile{Data: []byte(`ALTER TABLE a ADD COLUMN c TEXT;`)}
	if ran, err = Apply(ctx, db, fsys); err != nil || len(ran) != 1 || ran[0].Version != 3 {
		t.Fatalf("incremental: ran=%v err=%v", ran, err)
	}
}

func TestRejectsBadFileSets(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"gap":       files(map[string]string{"0001_a.sql": "SELECT 1;", "0003_c.sql": "SELECT 1;"}),
		"duplicate": files(map[string]string{"0001_a.sql": "SELECT 1;", "0001_b.sql": "SELECT 1;"}),
		"bad name":  files(map[string]string{"1_a.sql": "SELECT 1;"}),
		"not first": files(map[string]string{"0002_a.sql": "SELECT 1;"}),
	}
	for name, fsys := range cases {
		if _, err := Load(fsys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRejectsEditedMigration(t *testing.T) {
	db, ctx := openDB(t), context.Background()
	if _, err := Apply(ctx, db, files(map[string]string{"0001_a.sql": `CREATE TABLE a (id INTEGER);`})); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(ctx, db, files(map[string]string{"0001_a.sql": `CREATE TABLE a (id INTEGER, x TEXT);`}))
	if err == nil || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("err = %v", err)
	}
}

func TestRejectsNewerDatabase(t *testing.T) {
	db, ctx := openDB(t), context.Background()
	two := files(map[string]string{"0001_a.sql": `CREATE TABLE a (id INTEGER);`, "0002_b.sql": `CREATE TABLE b (id INTEGER);`})
	if _, err := Apply(ctx, db, two); err != nil {
		t.Fatal(err)
	}
	delete(two, "0002_b.sql")
	if _, err := Apply(ctx, db, two); err == nil || !strings.Contains(err.Error(), "older dtyd") {
		t.Fatalf("err = %v", err)
	}
}

func TestFailedMigrationLeavesNoTrace(t *testing.T) {
	db, ctx := openDB(t), context.Background()
	fsys := files(map[string]string{
		"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
		"0002_b.sql": `CREATE TABLE b (id INTEGER); INSERT INTO nope VALUES (1);`,
	})
	if _, err := Apply(ctx, db, fsys); err == nil {
		t.Fatal("expected failure")
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM ` + NAME_TABLE).Scan(&n)
	if n != 1 {
		t.Fatalf("%d migrations recorded", n)
	}
	if _, err := db.Exec(`SELECT * FROM b`); err == nil {
		t.Fatal("partial migration 0002 was not rolled back")
	}
}

func TestRealMigrationsLoad(t *testing.T) {
	ms, err := Load(migrations.FS)
	if err != nil || len(ms) == 0 {
		t.Fatalf("%v %v", ms, err)
	}
}
