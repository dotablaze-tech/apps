package audit

import (
	"context"
	"net"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/store"
)

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// Only rows under ids unique to this run are written or deleted.
func TestSQLStoreAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	if u, err := url.Parse(dsn); dsn == "" || err != nil || !loopback(u.Hostname()) ||
		os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" {
		t.Skip("needs a loopback BLAZEBOT_TEST_DATABASE_URL and BLAZEBOT_TEST_DATABASE_THROWAWAY=1")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	s := sqlStore{db: db}
	run := "test-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	first, second := run+"-1", run+"-2"
	t.Cleanup(func() { _ = s.Delete(ctx, first, second) })

	// Postgres keeps microseconds and returns its own time zone.
	created := time.Now().UTC().Truncate(time.Microsecond)
	want := Message{
		ID: first, GuildID: run, ChannelID: "c", AuthorID: "a", Content: "héllo", CreatedAt: created,
		Attachments: []Attachment{{Filename: "f.png", URL: "https://cdn/f.png"}},
	}
	if err := s.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	get := func(id string) (Message, bool) {
		t.Helper()
		m, ok, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		m.CreatedAt = m.CreatedAt.UTC()
		if m.EditedAt != nil {
			utc := m.EditedAt.UTC()
			m.EditedAt = &utc
		}
		return m, ok
	}
	if got, ok := get(first); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, ok)
	}

	edited := created.Add(time.Minute)
	want.Content, want.Attachments, want.EditedAt = "bye", nil, &edited
	if err := s.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, _ := get(first); !reflect.DeepEqual(got, want) {
		t.Fatalf("after edit %+v", got)
	}

	// A create or an older edit handled late must not undo a newer one.
	older := created.Add(time.Second)
	for _, at := range []*time.Time{nil, &older} {
		stale := want
		stale.Content, stale.EditedAt = "stale", at
		if err := s.Save(ctx, stale); err != nil {
			t.Fatal(err)
		}
		if got, _ := get(first); !reflect.DeepEqual(got, want) {
			t.Fatalf("after a stale save %+v", got)
		}
	}

	if err := s.Save(ctx, Message{ID: second, GuildID: run, ChannelID: "c", AuthorID: "a", CreatedAt: created.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	n, err := s.Purge(ctx, run, created.Add(time.Second))
	if err != nil || n != 1 {
		t.Fatalf("purged %d %v", n, err)
	}
	if _, ok := get(first); ok {
		t.Fatal("expired row kept")
	}
	// The unscoped form, with a cutoff no real row can be older than.
	if _, err := s.Purge(ctx, "", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, second, "missing"); err != nil {
		t.Fatal(err)
	}
	if _, ok := get(second); ok {
		t.Fatal("deleted row kept")
	}
}
