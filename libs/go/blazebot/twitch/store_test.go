package twitch

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/store"
)

// The shared tables are written to, so only a local throwaway server will do.
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BLAZEBOT_TEST_DATABASE_URL not set")
	}
	u, err := url.Parse(dsn)
	local := err == nil && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
	if !local || os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" {
		t.Skip("needs a loopback BLAZEBOT_TEST_DATABASE_URL and BLAZEBOT_TEST_DATABASE_THROWAWAY=1")
	}
	return dsn
}

func TestSQLStoreAgainstPostgres(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, config.App{DatabaseURL: testDSN(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	guild := "twitch-test-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, "DELETE FROM stream_state WHERE guild_id = $1", guild) })
	s := sqlStore{db}

	get := func() record {
		t.Helper()
		got, err := s.Get(ctx, guild, "100")
		if err != nil {
			t.Fatal(err)
		}
		if !got.StartedAt.IsZero() {
			got.StartedAt = got.StartedAt.UTC()
		}
		got.LastSeen = got.LastSeen.UTC()
		return got
	}
	if got := get(); got != (record{}) {
		t.Fatalf("missing row: %+v", got)
	}

	want := record{BroadcasterID: "100", Login: "dotablaze", Live: true, StreamID: "42", ChannelID: "10",
		MessageID: "99", StartedAt: time.Date(2026, 11, 29, 8, 38, 0, 0, time.UTC),
		LastSeen: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)}
	for _, login := range []string{"dotablaze", "renamed"} {
		want.Login = login
		if err := s.Save(ctx, guild, want); err != nil {
			t.Fatal(err)
		}
		if got := get(); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}

	want.Live = false
	if err := s.Save(ctx, guild, want); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
