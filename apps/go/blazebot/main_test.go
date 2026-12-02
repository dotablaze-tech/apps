package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/liveness" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	if err := runHealthcheck(context.Background(), u.Port()); err != nil {
		t.Fatalf("expected healthy, got %v", err)
	}
	status = http.StatusServiceUnavailable
	if err := runHealthcheck(context.Background(), u.Port()); err == nil {
		t.Fatal("expected error for non-200")
	}
	srv.Close()
	if err := runHealthcheck(context.Background(), u.Port()); err == nil {
		t.Fatal("expected error when nothing is listening")
	}
}

func TestLoadGuildsToleratesOnlyAMissingDefaultFile(t *testing.T) {
	g, err := loadGuilds(config.DefaultGuildConfigFile, quiet())
	if err != nil || len(g.IDs()) != 0 {
		t.Fatalf("default path: %v %v", g, err)
	}
	if _, err := loadGuilds(filepath.Join(t.TempDir(), "typo.json"), quiet()); err == nil {
		t.Fatal("an explicitly configured file that is missing must fail")
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// A slow database or migration must not fail the liveness probe.
func TestRunServesProbesWhileDatabaseHangs(t *testing.T) {
	// Accepts TCP connections and never answers.
	db, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	cfg := config.App{
		APIPort:         freePort(t),
		BotToken:        "unused",
		DatabaseURL:     "postgres://u:p@" + db.Addr().String() + "/x?sslmode=disable&connect_timeout=2",
		GuildConfigFile: config.DefaultGuildConfigFile,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, quiet()) }()

	base := "http://127.0.0.1:" + cfg.APIPort
	status := func(path string) int {
		resp, err := http.Get(base + path)
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	deadline := time.Now().Add(5 * time.Second)
	for status("/liveness") != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("liveness never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := status("/readiness"); got != http.StatusServiceUnavailable {
		t.Fatalf("readiness %d", got)
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected the interrupted database connect to be reported")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after cancel")
	}
}

// onGuildCreate is a module that only watches GuildCreate.
type onGuildCreate func()

func (onGuildCreate) Name() string { return "watcher" }

func (fn onGuildCreate) Init(r *bot.Router, _ bot.Deps) error {
	bot.On(r, func(context.Context, *discordgo.GuildCreate) { fn() })
	return nil
}

// A module reconciling on GuildCreate may take a long time.
func TestMembersAreRequestedBeforeModulesSeeTheGuild(t *testing.T) {
	var order []string
	router := bot.NewRouter(config.App{}, quiet())
	err := register(router, bot.Deps{Log: quiet()},
		func(guildID string) error {
			order = append(order, "request "+guildID)
			return nil
		},
		onGuildCreate(func() { order = append(order, "module") }))
	if err != nil {
		t.Fatal(err)
	}

	router.Dispatch(t.Context(), &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: "1"}})

	if want := []string{"request 1", "module"}; !slices.Equal(order, want) {
		t.Fatalf("order %q, want %q", order, want)
	}
}
