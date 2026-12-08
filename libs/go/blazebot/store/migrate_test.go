package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

// A lower number can arrive after a higher one was already applied.
func TestPendingSkipsAppliedAndRunsLateLowerNumbers(t *testing.T) {
	all := []migration{{version: "0001_core", checksum: "a"}, {version: "0002_audit", checksum: "b"}, {version: "0003_levels", checksum: "c"}}
	got, err := pending(all, map[string]string{"0001_core": "a", "0003_levels": "c"})
	if err != nil || !reflect.DeepEqual(names(got), []string{"0002_audit"}) {
		t.Fatalf("got %v, %v", names(got), err)
	}
	left, err := pending(all, map[string]string{"0001_core": "a", "0002_audit": "b", "0003_levels": "c"})
	if err != nil || len(left) != 0 {
		t.Fatalf("second run must be a no-op, got %v, %v", names(left), err)
	}
}

func TestPendingRejectsEditedMigration(t *testing.T) {
	all := []migration{{version: "0001_core", checksum: "new"}}
	if _, err := pending(all, map[string]string{"0001_core": "old"}); err == nil {
		t.Fatal("expected an error for an edited migration")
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

// throwawayDB creates a database for this test alone and drops it afterwards,
// so the test never touches a schema someone else uses, whatever server the
// URL points at.
func throwawayDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	admin, err := Open(ctx, config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("blazebot_migrate_test_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	// Registered after admin's Close, so it runs first, and before anything
	// else can fail, so the database never outlives the test.
	t.Cleanup(func() {
		if _, err := admin.ExecContext(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := Open(ctx, config.App{DatabaseURL: u.String()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// A dbname query parameter would override the path.
	var current string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != name {
		t.Fatalf("connected to %q, not the throwaway database %q", current, name)
	}
	return db
}

func TestMigrateAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BLAZEBOT_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db := throwawayDB(t, dsn)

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
	if _, err := db.ExecContext(ctx, "INSERT INTO welcomes (guild_id, user_id) VALUES ('1', '2')"); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.QueryRowContext(ctx,
		"SELECT table_schema FROM information_schema.tables WHERE table_name = 'welcomes'").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if schema != "blazebot" {
		t.Fatalf("welcomes created in %q", schema)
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
