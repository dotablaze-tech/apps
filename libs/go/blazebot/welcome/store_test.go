package welcome_test

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"libs/go/blazebot/config"
	"libs/go/blazebot/store"
	"libs/go/blazebot/welcome"
)

// memStore is the in-memory welcome.Store; storeContract keeps it honest
// against the SQL one.
type memStore struct {
	mu   sync.Mutex
	rows map[[2]string]welcome.Record
}

func newMemStore() *memStore { return &memStore{rows: map[[2]string]welcome.Record{}} }

func (s *memStore) Get(_ context.Context, g, u string) (welcome.Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[[2]string{g, u}]
	return r, ok, nil
}

func (s *memStore) ClaimWelcome(_ context.Context, g, u string, since, at time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rows[[2]string{g, u}]
	if !r.WelcomedAt.IsZero() && !r.WelcomedAt.Before(since) {
		return false, nil
	}
	r.WelcomedAt = at
	s.rows[[2]string{g, u}] = r
	return true, nil
}

func (s *memStore) ReleaseWelcome(_ context.Context, g, u string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.rows[[2]string{g, u}]; ok {
		r.WelcomedAt = time.Time{}
		s.rows[[2]string{g, u}] = r
	}
	return nil
}

func (s *memStore) MarkRolesGranted(_ context.Context, g, u string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rows[[2]string{g, u}]
	r.RolesGrantedAt = at
	s.rows[[2]string{g, u}] = r
	return nil
}

func (s *memStore) Delete(_ context.Context, g, u string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, [2]string{g, u})
	return nil
}

func storeContract(t *testing.T, s welcome.Store, g, u string) {
	t.Helper()
	ctx := context.Background()
	joined := time.Date(2026, 1, 1, 12, 0, 0, 123456000, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	get := func() (welcome.Record, bool) {
		t.Helper()
		r, ok, err := s.Get(ctx, g, u)
		must(err)
		return r, ok
	}
	claim := func(since, at time.Time) bool {
		t.Helper()
		ok, err := s.ClaimWelcome(ctx, g, u, since, at)
		must(err)
		return ok
	}

	if _, ok := get(); ok {
		t.Fatal("unknown member must not be found")
	}
	if !claim(joined, joined) {
		t.Fatal("first claim")
	}
	if claim(joined, joined.Add(time.Minute)) {
		t.Fatal("second claim in the same membership")
	}
	r, ok := get()
	if !ok || !r.WelcomedAt.Equal(joined) || !r.RolesGrantedAt.IsZero() {
		t.Fatalf("after claim: %v %+v", ok, r)
	}

	must(s.MarkRolesGranted(ctx, g, u, joined.Add(time.Second)))
	if r, _ := get(); !r.RolesGrantedAt.Equal(joined.Add(time.Second)) || !r.WelcomedAt.Equal(joined) {
		t.Fatalf("after grant: %+v", r)
	}

	// An unknown join time must not reopen an existing claim.
	if claim(time.Time{}, joined.Add(time.Minute)) {
		t.Fatal("claim with no join time")
	}

	rejoined := joined.Add(time.Hour)
	if !claim(rejoined, rejoined) {
		t.Fatal("a later membership must be claimable")
	}
	must(s.ReleaseWelcome(ctx, g, u))
	if r, ok := get(); !ok || !r.WelcomedAt.IsZero() {
		t.Fatalf("after release: %v %+v", ok, r)
	}
	if !claim(rejoined, rejoined) {
		t.Fatal("a released claim must be claimable")
	}

	must(s.Delete(ctx, g, u))
	if _, ok := get(); ok {
		t.Fatal("deleted member still found")
	}
	// A grant can be the first thing recorded about a member.
	must(s.MarkRolesGranted(ctx, g, u, joined))
	if r, ok := get(); !ok || !r.WelcomedAt.IsZero() || !r.RolesGrantedAt.Equal(joined) {
		t.Fatalf("grant only: %v %+v", ok, r)
	}
	must(s.Delete(ctx, g, u))
}

func TestMemStoreContract(t *testing.T) { storeContract(t, newMemStore(), "g", "u") }

func TestSQLStoreContract(t *testing.T) {
	dsn := os.Getenv("BLAZEBOT_TEST_DATABASE_URL")
	// Writes to the database it is given, so only a local throwaway server
	// qualifies, never a port-forward to a shared one.
	if !throwaway(dsn) {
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
	id := strconv.FormatInt(time.Now().UnixNano(), 10)
	storeContract(t, welcome.NewSQLStore(db), "test-"+id, "user-"+id)
}

func throwaway(dsn string) bool {
	u, err := url.Parse(dsn)
	if err != nil || os.Getenv("BLAZEBOT_TEST_DATABASE_THROWAWAY") != "1" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
}
