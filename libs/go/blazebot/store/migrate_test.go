package store

import (
	"context"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"libs/go/blazebot/config"
)

func names(m []migration) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v.version)
	}
	return out
}

func file(sql string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(sql)} }

func TestLoadMigrationsOrdersByFilename(t *testing.T) {
	got, err := loadMigrations(fstest.MapFS{
		"migrations/0003_levels.sql": file("c"),
		"migrations/0001_core.sql":   file("a"),
		"migrations/0002_audit.sql":  file("b"),
		"migrations/README.md":       file("ignored"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(names(got), []string{"0001_core", "0002_audit", "0003_levels"}) || got[0].sql != "a" {
		t.Fatalf("got %v", got)
	}
}

func TestLoadMigrationsRejectsBadNames(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"unnumbered": {"migrations/audit.sql": file("a")},
		"collision": {
			"migrations/0002_audit.sql":  file("a"),
			"migrations/0002_levels.sql": file("b"),
		},
	} {
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// Feature branches merge in any order, so a lower number can arrive after a
// higher one was already applied.
func TestPendingSkipsAppliedAndRunsLateLowerNumbers(t *testing.T) {
	all := []migration{{version: "0001_core"}, {version: "0002_audit"}, {version: "0003_levels"}}
	got := pending(all, map[string]bool{"0001_core": true, "0003_levels": true})
	if !reflect.DeepEqual(names(got), []string{"0002_audit"}) {
		t.Fatalf("got %v", names(got))
	}
	if left := pending(all, map[string]bool{"0001_core": true, "0002_audit": true, "0003_levels": true}); len(left) != 0 {
		t.Fatalf("second run must be a no-op, got %v", names(left))
	}
}

func TestEmbeddedMigrationsStartWithCore(t *testing.T) {
	got, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].version != "0001_core" {
		t.Fatalf("got %v", names(got))
	}
}

func query(t *testing.T, dsn string) url.Values {
	t.Helper()
	got, err := withDefaults(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestConnectionDefaults(t *testing.T) {
	q := query(t, "postgres://u:p@h:5432/db?sslmode=disable")
	if q.Get("search_path") != "blazebot" || q.Get("sslmode") != "disable" {
		t.Fatalf("got %v", q)
	}
	// The driver's handshake ignores context cancellation, so without a
	// timeout a silent server blocks boot and shutdown forever.
	if q.Get("connect_timeout") != "10" {
		t.Fatalf("connect_timeout %q", q.Get("connect_timeout"))
	}
	if got := query(t, "postgres://h/db?connect_timeout=3").Get("connect_timeout"); got != "3" {
		t.Fatalf("an explicit connect_timeout must win, got %q", got)
	}
}

func TestOpenDoesNotEchoPasswordForBadURL(t *testing.T) {
	_, err := Open(context.Background(), config.App{DatabaseURL: "postgres://u:hunter2@h:notaport/db"})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err %v", err)
	}
}

func TestMigrateAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BLAZEBOT_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := Open(ctx, config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, "DROP SCHEMA IF EXISTS blazebot CASCADE"); err != nil {
		t.Fatal(err)
	}

	// Two bots booting at once must not both apply the same file.
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- Migrate(ctx, db) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("rerun: %v", err)
	}

	all, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != len(all) {
		t.Fatalf("applied %d, want %d", applied, len(all))
	}
	// Unqualified names resolve in schema blazebot.
	if _, err := db.ExecContext(ctx, "INSERT INTO guilds (id) VALUES ('1')"); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.QueryRowContext(ctx,
		"SELECT table_schema FROM information_schema.tables WHERE table_name = 'guilds'").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if schema != "blazebot" {
		t.Fatalf("guilds created in %q", schema)
	}

	// A failing file rolls back whole and is not recorded.
	err = apply(ctx, db, []migration{{version: "9999_broken", sql: "CREATE TABLE half (id int); SELECT nope;"}})
	if err == nil {
		t.Fatal("expected error")
	}
	var half bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('blazebot.half') IS NOT NULL").Scan(&half); err != nil {
		t.Fatal(err)
	}
	if half {
		t.Fatal("failed migration left a table behind")
	}
}
