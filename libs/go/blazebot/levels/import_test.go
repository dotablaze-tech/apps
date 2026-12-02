package levels_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"libs/go/blazebot/levels"
)

// mee6 serves pages of players like the leaderboard endpoint and records the
// requests.
func mee6(t *testing.T, pages ...string) (*levels.MEE6, *[]*http.Request) {
	t.Helper()
	var requests []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		n, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body := ""
		if n < len(pages) {
			body = pages[n]
		}
		_, _ = fmt.Fprintf(w, `{"page":%d,"players":[%s]}`, n, body)
	}))
	t.Cleanup(srv.Close)
	client := levels.NewMEE6()
	client.BaseURL = srv.URL
	return client, &requests
}

func player(id, name string, xp, messages int64, level int) string {
	return fmt.Sprintf(`{"id":%q,"username":%q,"xp":%d,"message_count":%d,"level":%d,"avatar":"x"}`, id, name, xp, messages, level)
}

func TestMEE6ReadsPagesUntilOneIsEmpty(t *testing.T) {
	client, requests := mee6(t,
		player("1", "one", 300, 20, 2)+","+player("2", "two", 200, 10, 1),
		// A member moving down between fetches shows up on two pages.
		player("2", "two", 200, 10, 1)+","+player("3", "three", 100, 5, 1))

	got, err := client.Players(context.Background(), "42")

	if err != nil {
		t.Fatal(err)
	}
	want := []levels.Player{
		{ID: "1", Username: "one", XP: 300, Messages: 20, Level: 2},
		{ID: "2", Username: "two", XP: 200, Messages: 10, Level: 1},
		{ID: "3", Username: "three", XP: 100, Messages: 5, Level: 1},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("players %+v", got)
	}
	if len(*requests) != 3 {
		t.Fatalf("%d requests", len(*requests))
	}
	first := (*requests)[0]
	if first.URL.Path != "/api/plugins/levels/leaderboard/42" || first.URL.Query().Get("limit") != "1000" {
		t.Fatalf("url %s", first.URL)
	}
	if agent := first.UserAgent(); agent == "" || strings.HasPrefix(agent, "Go-http-client") {
		t.Fatalf("user agent %q", agent)
	}
}

// A truncated leaderboard must not pass for a whole one.
func TestMEE6StopsAtThePageCap(t *testing.T) {
	pages := make([]string, 60)
	for i := range pages {
		pages[i] = player(strconv.Itoa(i+1), "n", 1, 1, 0)
	}
	client, requests := mee6(t, pages...)
	if _, err := client.Players(context.Background(), "42"); err == nil {
		t.Fatal("expected an error")
	}
	if len(*requests) != 50 {
		t.Fatalf("%d requests", len(*requests))
	}
}

func TestMEE6Errors(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"status":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) },
		"garbage": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") },
		"no id":   func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"players":[{"xp":1}]}`) },
	} {
		srv := httptest.NewServer(handler)
		client := levels.NewMEE6()
		client.BaseURL = srv.URL
		if _, err := client.Players(context.Background(), "42"); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		srv.Close()
	}
}

func TestMEE6ClientHasATimeout(t *testing.T) {
	if levels.NewMEE6().Client.Timeout <= 0 {
		t.Fatal("a silent server would hang the import")
	}
}

type boards struct {
	fetches [][]levels.Player
	errs    []error
	n       int
}

func (b *boards) Players(context.Context, string) ([]levels.Player, error) {
	i := b.n
	b.n++
	if i < len(b.errs) && b.errs[i] != nil {
		return nil, b.errs[i]
	}
	return b.fetches[min(i, len(b.fetches)-1)], nil
}

func board(players ...levels.Player) *boards { return &boards{fetches: [][]levels.Player{players}} }

func (s *fakeStore) Import(_ context.Context, guild string, players []levels.Player, _ time.Time, allowDecrease bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for _, p := range players {
		if r := s.rows[[2]string{guild, p.ID}]; r != nil && !allowDecrease && (p.XP < r.xp || p.Messages < r.messages) {
			return levels.ErrWouldDecrease
		}
	}
	s.imports++
	for _, p := range players {
		r := s.rows[[2]string{guild, p.ID}]
		if r == nil {
			r = &row{}
			s.rows[[2]string{guild, p.ID}] = r
		}
		r.xp, r.messages = p.XP, p.Messages
		s.names[p.ID] = p.Username
	}
	return nil
}

var (
	alice = levels.Player{ID: "1", Username: "alice", XP: 300, Messages: 20, Level: 2}
	bob   = levels.Player{ID: "2", Username: "bob", XP: 200, Messages: 10, Level: 1}
)

func runImport(t *testing.T, source levels.Leaderboard, s *fakeStore, dryRun bool) (string, error) {
	t.Helper()
	return importWith(t, source, s, levels.ImportRequest{DryRun: dryRun})
}

func importWith(t *testing.T, source levels.Leaderboard, s levels.ImportStore, req levels.ImportRequest) (string, error) {
	t.Helper()
	req.Source, req.Target = "42", guild
	var out bytes.Buffer
	err := levels.Import(context.Background(), source, s, req, time.Now(), &out)
	return out.String(), err
}

func wantLines(t *testing.T, got string, want ...string) {
	t.Helper()
	if got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("output:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestDryRunReportsTheDiffAndWritesNothing(t *testing.T) {
	s := newStore()
	s.rows[[2]string{guild, "2"}] = &row{xp: 15, messages: 1}
	s.rows[[2]string{guild, "blazebot-only"}] = &row{xp: 15, messages: 1}
	carol := levels.Player{ID: "3", Username: "carol", XP: 100, Messages: 5, Level: 1}
	s.rows[[2]string{guild, "3"}] = &row{xp: 100, messages: 5}

	out, err := runImport(t, board(alice, bob, carol), s, true)

	if err != nil {
		t.Fatal(err)
	}
	wantLines(t, out,
		"MEE6 42 -> guild 1: 3 players",
		"added 1, changed 1, unchanged 1, decreases 0",
		"changed 2 bob: xp 15 -> 200, messages 1 -> 10",
		"dry run: nothing written")
	if s.imports != 0 || len(s.rows) != 3 || s.get(guild, "2").xp != 15 {
		t.Fatalf("store written: %d %+v", s.imports, s.rows)
	}
}

func TestImportTakesMEE6ValuesAndVerifies(t *testing.T) {
	s := newStore()
	s.rows[[2]string{guild, "2"}] = &row{xp: 15, messages: 1}

	out, err := runImport(t, board(alice, bob), s, false)

	if err != nil {
		t.Fatal(err)
	}
	wantLines(t, out,
		"MEE6 42 -> guild 1: 2 players",
		"added 1, changed 1, unchanged 0, decreases 0",
		"changed 2 bob: xp 15 -> 200, messages 1 -> 10",
		"imported 2 players",
		"verification: 0 rows differ from MEE6")
	if a, b := s.get(guild, "1"), s.get(guild, "2"); a.xp != 300 || a.messages != 20 || b.xp != 200 || b.messages != 10 {
		t.Fatalf("rows %+v %+v", a, b)
	}

	again, err := runImport(t, board(alice, bob), s, false)
	if err != nil {
		t.Fatal(err)
	}
	wantLines(t, again,
		"MEE6 42 -> guild 1: 2 players",
		"added 0, changed 0, unchanged 2, decreases 0",
		"imported 2 players",
		"verification: 0 rows differ from MEE6")
}

// aheadOfMEE6 holds a member with more XP than MEE6 reports and one with more
// messages only.
func aheadOfMEE6() *fakeStore {
	s := newStore()
	s.rows[[2]string{guild, "1"}] = &row{xp: 320, messages: 20}
	s.rows[[2]string{guild, "2"}] = &row{xp: 200, messages: 11}
	return s
}

var decreaseRows = []string{
	"added 1, changed 2, unchanged 0, decreases 2",
	"changed 1 alice: xp 320 -> 300, messages 20 -> 20",
	"changed 2 bob: xp 200 -> 200, messages 11 -> 10",
	"decrease 1 alice: xp 320 -> 300, messages 20 -> 20",
	"decrease 2 bob: xp 200 -> 200, messages 11 -> 10",
}

var dave = levels.Player{ID: "4", Username: "dave", XP: 15, Messages: 1}

func TestImportRefusesToLowerAnyone(t *testing.T) {
	for name, c := range map[string]struct {
		dryRun bool
		tail   []string
	}{
		"real run": {},
		"dry run": {dryRun: true, tail: []string{
			"a real run would refuse these decreases without --allow-decrease",
			"dry run: nothing written",
		}},
	} {
		s := aheadOfMEE6()

		out, err := runImport(t, board(dave, alice, bob), s, c.dryRun)

		if refused := errors.Is(err, levels.ErrWouldDecrease); refused == c.dryRun {
			t.Errorf("%s: err %v", name, err)
		}
		wantLines(t, out, slices.Concat([]string{"MEE6 42 -> guild 1: 3 players"}, decreaseRows, c.tail)...)
		if s.imports != 0 || len(s.rows) != 2 || s.get(guild, "1").xp != 320 || s.get(guild, "2").messages != 11 {
			t.Errorf("%s: store written: %d %+v", name, s.imports, s.rows)
		}
	}
}

func TestImportLowersWhenAllowed(t *testing.T) {
	s := aheadOfMEE6()

	out, err := importWith(t, board(dave, alice, bob), s, levels.ImportRequest{AllowDecrease: true})

	if err != nil {
		t.Fatal(err)
	}
	wantLines(t, out, slices.Concat([]string{"MEE6 42 -> guild 1: 3 players"}, decreaseRows,
		[]string{"imported 3 players", "verification: 0 rows differ from MEE6"})...)
	if a, b := s.get(guild, "1"), s.get(guild, "2"); a.xp != 300 || b.messages != 10 {
		t.Fatalf("rows %+v %+v", a, b)
	}
}

// Verification fetches again, so it also catches a member who gained XP while
// the import ran.
func TestImportReportsRowsThatDifferFromAFreshFetch(t *testing.T) {
	moved := alice
	moved.XP = 320
	source := &boards{fetches: [][]levels.Player{{alice, bob}, {moved, bob, dave}}}

	out, err := runImport(t, source, newStore(), false)

	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"verification: 2 rows differ from MEE6",
		"differs 1 alice: xp 300, messages 20; MEE6 xp 320, messages 20",
		"differs 4 dave: not imported; MEE6 xp 15, messages 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestImportFailures(t *testing.T) {
	down := errors.New("down")
	for name, c := range map[string]struct {
		source levels.Leaderboard
		err    error
		writes int
	}{
		// An empty answer is more likely a wrong ID than an empty server.
		"empty leaderboard":  {source: board()},
		"fetch":              {source: &boards{errs: []error{down}, fetches: [][]levels.Player{{alice}}}},
		"store":              {source: board(alice), err: down},
		"verification fetch": {source: &boards{errs: []error{nil, down}, fetches: [][]levels.Player{{alice}}}, writes: 1},
	} {
		s := newStore()
		s.err = c.err
		out, err := runImport(t, c.source, s, false)
		if err == nil || s.imports != c.writes {
			t.Errorf("%s: err %v, writes %d\n%s", name, err, s.imports, out)
		}
		if strings.Contains(out, "0 rows differ") {
			t.Errorf("%s: claimed verified", name)
		}
	}
}
