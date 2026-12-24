package levels_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/levels"
	"libs/go/blazebot/store"
)

// postgres returns a SQL store and two guild IDs no other run uses.
func postgres(t *testing.T) (*levels.SQLStore, string, string) {
	t.Helper()
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	// Running the migrations changes the schema, so only a local throwaway
	// server will do, never a port-forward to a shared database.
	u, err := url.Parse(dsn)
	if dsn == "" || err != nil || os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" ||
		(u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Skip("needs a loopback BLAZEBOT_TEST_DATABASE_URL and BLAZEBOT_TEST_DATABASE_THROWAWAY=1")
	}
	db, err := store.Open(context.Background(), config.App{DatabaseURL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("levels-test-%d", time.Now().UnixNano())
	a, b := id+"-a", id+"-b"
	t.Cleanup(func() {
		for _, q := range []string{
			"DELETE FROM member_xp WHERE guild_id IN ($1, $2)",
			"DELETE FROM mee6_import WHERE guild_id IN ($1, $2)",
		} {
			if _, err := db.ExecContext(context.Background(), q, a, b); err != nil {
				t.Error(err)
			}
		}
		_ = db.Close()
	})
	return levels.NewSQLStore(db), a, b
}

func TestSQLAwardHonoursTheCooldown(t *testing.T) {
	s, g, _ := postgres(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	award := func(after time.Duration, xp int64) (int64, bool) {
		total, awarded, err := s.Award(ctx, g, "u", xp, start.Add(after), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return total, awarded
	}

	if total, ok := award(0, 20); !ok || total != 20 {
		t.Fatalf("first message: %d %v", total, ok)
	}
	if _, ok := award(0, 20); ok {
		t.Fatal("a second message at the same instant was awarded")
	}
	if _, ok := award(59*time.Second, 20); ok {
		t.Fatal("awarded inside the cooldown")
	}
	if total, ok := award(time.Minute, 15); !ok || total != 35 {
		t.Fatalf("after the cooldown: %d %v", total, ok)
	}
	got, err := s.Members(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []levels.Member{{UserID: "u", XP: 35, Messages: 2}}) {
		t.Fatalf("members %+v", got)
	}
}

func TestSQLAwardedSinceKeepsTheGuildsRecentMembers(t *testing.T) {
	s, g, other := postgres(t)
	ctx := context.Background()
	since := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, a := range []struct {
		guild, user string
		xp          int64
		at          time.Time
	}{
		{g, "before", 25, since.Add(-time.Second)},
		{g, "cutoff", 15, since},
		{g, "after", 20, since.Add(time.Hour)},
		{other, "elsewhere", 20, since.Add(time.Hour)},
	} {
		if _, _, err := s.Award(ctx, a.guild, a.user, a.xp, a.at, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.AwardedSince(ctx, g, since)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []levels.Member{{UserID: "after", XP: 20, Messages: 1}, {UserID: "cutoff", XP: 15, Messages: 1}}) {
		t.Fatalf("members %+v", got)
	}
}

func TestSQLConcurrentMessagesAwardOnce(t *testing.T) {
	s, g, _ := postgres(t)
	now := time.Now()
	var awards atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, awarded, err := s.Award(context.Background(), g, "u", 20, now, time.Minute)
			if err != nil {
				t.Error(err)
			}
			if awarded {
				awards.Add(1)
			}
		})
	}
	wg.Wait()
	got, err := s.Members(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if awards.Load() != 1 || !slices.Equal(got, []levels.Member{{UserID: "u", XP: 20, Messages: 1}}) {
		t.Fatalf("awards %d, members %+v", awards.Load(), got)
	}
}

func TestSQLRankAndPages(t *testing.T) {
	s, g, other := postgres(t)
	ctx := context.Background()
	now := time.Now()
	for user, xp := range map[string]int64{"b": 50, "a": 50, "c": 90, "d": 10} {
		if _, _, err := s.Award(ctx, g, user, xp, now, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Award(ctx, other, "z", 1000, now, time.Minute); err != nil {
		t.Fatal(err)
	}

	// Ties break by user ID so that ranks and pages agree.
	got, position, found, err := s.Rank(ctx, g, "b")
	if err != nil || !found || position != 3 || got != (levels.Member{UserID: "b", XP: 50, Messages: 1}) {
		t.Fatalf("rank %+v %d %v %v", got, position, found, err)
	}
	if _, _, found, err := s.Rank(ctx, g, "z"); err != nil || found {
		t.Fatalf("another guild's member: %v %v", found, err)
	}
	page, total, err := s.Page(ctx, g, 1, 2)
	if err != nil || total != 4 {
		t.Fatalf("total %d %v", total, err)
	}
	var ids []string
	for _, m := range page {
		ids = append(ids, m.UserID)
	}
	if !slices.Equal(ids, []string{"a", "b"}) {
		t.Fatalf("page %v", ids)
	}
}

func TestSQLImportIsIdempotentAndKeepsTheCooldown(t *testing.T) {
	s, g, other := postgres(t)
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if _, _, err := s.Award(ctx, g, "1", 20, now, time.Minute); err != nil {
		t.Fatal(err)
	}
	players := []levels.Player{
		{ID: "1", Username: "alice", XP: 300, Messages: 20, Level: 2},
		{ID: "2", Username: "bob", XP: 200, Messages: 10, Level: 1},
	}
	want := []levels.Member{
		{UserID: "1", Username: "alice", XP: 300, Messages: 20},
		{UserID: "2", Username: "bob", XP: 200, Messages: 10},
	}
	for run := range 2 {
		if err := s.Import(ctx, g, players, now.Add(time.Duration(run)*time.Second), false); err != nil {
			t.Fatal(err)
		}
		got, total, err := s.Page(ctx, g, 0, 10)
		if err != nil || total != 2 || !slices.Equal(got, want) {
			t.Fatalf("run %d: %d %+v %v", run, total, got, err)
		}
	}
	if _, awarded, err := s.Award(ctx, g, "1", 20, now.Add(30*time.Second), time.Minute); err != nil || awarded {
		t.Fatalf("import reset the cooldown: %v %v", awarded, err)
	}
	if total, awarded, err := s.Award(ctx, g, "2", 20, now, time.Minute); err != nil || !awarded || total != 220 {
		t.Fatalf("imported member: %d %v %v", total, awarded, err)
	}
	if got, err := s.Members(ctx, other); err != nil || len(got) != 0 {
		t.Fatalf("another guild was written: %+v %v", got, err)
	}
}

// The store itself refuses, for XP earned after the import compared the rows.
func TestSQLImportRefusesToLowerAnyone(t *testing.T) {
	s, g, _ := postgres(t)
	ctx := context.Background()
	if _, _, err := s.Award(ctx, g, "2", 20, time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	held := []levels.Member{{UserID: "2", XP: 20, Messages: 1}}
	for name, lower := range map[string]levels.Player{
		"xp":       {ID: "2", Username: "bob", XP: 19, Messages: 5},
		"messages": {ID: "2", Username: "bob", XP: 500, Messages: 0},
	} {
		newcomer := levels.Player{ID: "1", Username: "alice", XP: 300, Messages: 20}

		err := s.Import(ctx, g, []levels.Player{newcomer, lower}, time.Now(), false)

		if !errors.Is(err, levels.ErrWouldDecrease) {
			t.Fatalf("%s: err %v", name, err)
		}
		got, _, err := s.Page(ctx, g, 0, 10)
		if err != nil || !slices.Equal(got, held) {
			t.Fatalf("%s: something was written: %+v %v", name, got, err)
		}
	}

	if err := s.Import(ctx, g, []levels.Player{{ID: "2", Username: "bob", XP: 19, Messages: 1}}, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if xp, err := s.XP(ctx, g, "2"); err != nil || xp != 19 {
		t.Fatalf("xp %d %v", xp, err)
	}
	if xp, err := s.XP(ctx, g, "nobody"); err != nil || xp != 0 {
		t.Fatalf("unknown member: %d %v", xp, err)
	}
}
