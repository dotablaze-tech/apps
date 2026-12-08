package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
)

type pinger struct{ err error }

func (p *pinger) PingContext(context.Context) error { return p.err }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func status(t *testing.T, s *Server, path string) int {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code
}

func TestReadinessFlipsOnReady(t *testing.T) {
	db := &pinger{}
	s := New(quiet())
	r := bot.NewRouter(config.App{WhitelistedGuilds: []string{"1"}}, quiet())
	bot.On(r, s.OnReady)

	if got := status(t, s, "/readiness"); got != http.StatusServiceUnavailable {
		t.Fatalf("before READY: %d", got)
	}
	if got := status(t, s, "/liveness"); got != http.StatusOK {
		t.Fatalf("liveness before READY: %d", got)
	}
	r.Dispatch(context.Background(), &discordgo.Ready{})
	if got := status(t, s, "/readiness"); got != http.StatusServiceUnavailable {
		t.Fatalf("ready without a database: %d", got)
	}
	s.SetDB(db)
	if got := status(t, s, "/readiness"); got != http.StatusOK {
		t.Fatalf("after READY: %d", got)
	}
	db.err = errors.New("down")
	if got := status(t, s, "/readiness"); got != http.StatusServiceUnavailable {
		t.Fatalf("database down: %d", got)
	}
	if got := status(t, s, "/liveness"); got != http.StatusOK {
		t.Fatalf("liveness with database down: %d", got)
	}
}

func TestServeStopsWhenContextEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(quiet()).Serve(ctx, ln) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/liveness")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestGatewayLossFailsReadinessAtOnceAndLivenessAfterMaxDown(t *testing.T) {
	s := New(quiet())
	s.SetDB(&pinger{})
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	var up atomic.Bool
	s.SetGateway(up.Load)
	r := bot.NewRouter(config.App{WhitelistedGuilds: []string{"1"}}, quiet())
	bot.On(r, s.OnReady)
	want := func(when string, readiness, liveness int) {
		t.Helper()
		if got := status(t, s, "/readiness"); got != readiness {
			t.Fatalf("%s: readiness %d, want %d", when, got, readiness)
		}
		if got := status(t, s, "/liveness"); got != liveness {
			t.Fatalf("%s: liveness %d, want %d", when, got, liveness)
		}
	}

	// Startup takes as long as it takes; only a lost connection counts.
	now = now.Add(maxDown + time.Minute)
	want("before READY", http.StatusServiceUnavailable, http.StatusOK)

	up.Store(true)
	r.Dispatch(t.Context(), &discordgo.Ready{})
	want("connected", http.StatusOK, http.StatusOK)

	up.Store(false)
	want("just lost", http.StatusServiceUnavailable, http.StatusOK)
	now = now.Add(maxDown)
	want("lost for maxDown", http.StatusServiceUnavailable, http.StatusOK)
	now = now.Add(time.Second)
	want("lost past maxDown", http.StatusServiceUnavailable, http.StatusServiceUnavailable)

	up.Store(true)
	want("reconnected", http.StatusOK, http.StatusOK)
	up.Store(false)
	now = now.Add(time.Minute)
	want("lost again, clock restarted", http.StatusServiceUnavailable, http.StatusOK)
}
