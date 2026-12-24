package promo_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/promo"
	"libs/go/blazebot/store"
)

func postgres(t *testing.T) (promo.Store, string) {
	t.Helper()
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if dsn == "" || err != nil || os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Skip("needs a loopback BLAZEBOT_TEST_DATABASE_URL and BLAZEBOT_TEST_DATABASE_THROWAWAY=1")
	}
	db, err := store.Open(context.Background(), config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	guild := fmt.Sprintf("promo-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM blazebot.promo_state WHERE guild_id = $1`, guild)
		_ = db.Close()
	})
	return promo.NewSQLStore(db), guild
}

func TestSQLClaims(t *testing.T) {
	const cooldown = 6 * time.Hour
	s, guild := postgres(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 24, 12, 0, 0, 123456789, time.UTC)
	claim := func(at time.Time, want bool) {
		t.Helper()
		if ok, err := s.Claim(ctx, guild, user, at); err != nil || ok != want {
			t.Fatalf("claim at %s: %v %v, want %v", at, ok, err, want)
		}
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			ok, err := s.Claim(ctx, guild, user, base)
			if err != nil {
				t.Error(err)
			}
			if ok {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("%d concurrent claims succeeded, want 1", got)
	}
	claim(base.Add(cooldown-time.Second), false)
	claim(base.Add(cooldown), true)

	// Releasing an older claim must not free the newer one.
	if err := s.Release(ctx, guild, user, base); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, guild+"-other", user, base.Add(cooldown)); err != nil {
		t.Fatal(err)
	}
	claim(base.Add(cooldown+time.Hour), false)
	if err := s.Release(ctx, guild, user, base.Add(cooldown)); err != nil {
		t.Fatal(err)
	}
	claim(base.Add(cooldown+time.Hour), true)
}

func TestSQLOptOut(t *testing.T) {
	s, guild := postgres(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, out := range []bool{true, false} {
		if err := s.SetOptOut(ctx, guild, user, out); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.Claim(ctx, guild, user, at); err != nil || ok == out {
			t.Fatalf("opted out %v: claim %v %v", out, ok, err)
		}
	}
}
