package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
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
