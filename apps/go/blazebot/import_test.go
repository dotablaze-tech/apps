package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/levels"
	"libs/go/blazebot/store"
)

func TestParseImportArgs(t *testing.T) {
	got, err := parseImportArgs([]string{"--source-guild", "42", "--target-guild", "43", "--dry-run"})
	if err != nil || got != (levels.ImportRequest{Source: "42", Target: "43", DryRun: true}) {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = parseImportArgs([]string{"--source-guild", "42", "--target-guild", "43", "--allow-decrease"})
	if err != nil || !got.AllowDecrease || got.DryRun {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = parseImportArgs([]string{"-source-guild=42", "-target-guild=43"}); err != nil || got.DryRun || got.AllowDecrease {
		t.Fatalf("%+v %v", got, err)
	}
	for _, args := range [][]string{
		{},
		{"--source-guild", "42"},
		{"--target-guild", "43"},
		{"--source-guild", "42", "--target-guild", "<test guild>"},
		{"--source-guild", "../42", "--target-guild", "43"},
		{"--source-guild", "42", "--target-guild", "43", "--force"},
		{"--source-guild", "42", "--target-guild", "43", "dry-run"},
	} {
		// A mistyped flag must never fall through to a real import.
		if got, err := parseImportArgs(args); err == nil {
			t.Errorf("%q accepted as %+v", args, got)
		}
	}
}

func TestImportRefusesBadArgumentsBeforeConnecting(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if err := runImport(context.Background(), []string{"--dry-run"}, nil, io.Discard); err == nil {
		t.Fatal("expected a usage error")
	}
}

type onePlayer struct{}

func (onePlayer) Players(context.Context, string) ([]levels.Player, error) {
	return []levels.Player{{ID: "1", Username: "alice", XP: 300, Messages: 20, Level: 2}}, nil
}

// emptyDatabase creates a database with no schema and returns its URL. It is
// left behind: only a throwaway server is ever used.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if dsn == "" || err != nil || os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" ||
		(u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Skip("needs a loopback BLAZEBOT_TEST_DATABASE_URL and BLAZEBOT_TEST_DATABASE_THROWAWAY=1")
	}
	db, err := store.Open(context.Background(), config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	name := fmt.Sprintf("import_test_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(context.Background(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func TestImportDryRunWorksOnAnUnmigratedDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", emptyDatabase(t))
	t.Setenv("DISCORD_BOT_TOKEN", "unused")
	t.Setenv("MODE", "production")
	var out bytes.Buffer

	err := runImport(context.Background(),
		[]string{"--source-guild", "42", "--target-guild", "43", "--dry-run"}, onePlayer{}, &out)

	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"added 1, changed 0", "dry run: nothing written"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}
