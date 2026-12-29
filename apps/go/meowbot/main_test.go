package main

import (
	"context"
	"libs/go/meowbot/feature/db"
	"libs/go/meowbot/util"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestRunWithInvalidBotToken(t *testing.T) {
	// Run takes its database from util.Cfg, not its argument, so the developer's
	// own has to be replaced there.
	discord := newFakeDiscord(t, &fakeDiscord{refuse: "/gateway"})
	database := newFakePostgres(t)
	fake, err := url.Parse(discord.url)
	if err != nil {
		t.Fatal(err)
	}
	prevCfg, prevDB, prevTransport := util.Cfg, db.DB, http.DefaultTransport
	t.Cleanup(func() {
		_ = db.CloseDB()
		db.DB, http.DefaultTransport = prevDB, prevTransport
		util.Cfg.DatabaseURL, util.Cfg.DatabaseUser, util.Cfg.DatabasePassword = prevCfg.DatabaseURL, prevCfg.DatabaseUser, prevCfg.DatabasePassword
		util.Cfg.DatabaseHost, util.Cfg.DatabasePort, util.Cfg.DatabaseName = prevCfg.DatabaseHost, prevCfg.DatabasePort, prevCfg.DatabaseName
	})
	util.Cfg.DatabaseURL, util.Cfg.DatabaseUser, util.Cfg.DatabasePassword = "set", "meower", "unused"
	util.Cfg.DatabaseHost, util.Cfg.DatabasePort, util.Cfg.DatabaseName = "127.0.0.1", database.port, "meows"
	// Not restored: the API server's goroutine reads it and may outlive the test.
	util.Cfg.ApiPort = "0"
	t.Setenv("PGSSLMODE", "disable")
	http.DefaultTransport = onlyFake{fake, prevTransport}

	if err := Run(context.Background(), util.AppConfig{BotToken: ""}); err == nil {
		t.Error("Expected error due to empty bot token, got nil")
	}
	if !database.seen.has("user\x00meower\x00") || !discord.requests.has("/gateway") {
		t.Errorf("want the fakes used, got %q and %q", database.seen.all(), discord.requests.all())
	}
}

// Example for successful run test (would need deeper mocks/stubs)
func TestRunBootsUpBot(t *testing.T) {
	t.Skip("Skipping integration test: no local DB running")
}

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
	port := u.Port()

	if err := runHealthcheck(context.Background(), port); err != nil {
		t.Fatalf("expected healthy, got %v", err)
	}
	status = http.StatusServiceUnavailable
	if err := runHealthcheck(context.Background(), port); err == nil {
		t.Fatal("expected error for non-200")
	}
}

func TestRunHealthcheckConnectionRefused(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(srv.URL)
	srv.Close()
	if err := runHealthcheck(context.Background(), u.Port()); err == nil {
		t.Fatal("expected error when nothing is listening")
	}
}
