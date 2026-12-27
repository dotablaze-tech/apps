package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"
)

var (
	commandName = regexp.MustCompile(`^![A-Za-z0-9]+$`)
	userID      = regexp.MustCompile(`^[1-9][0-9]*$`)
)

type settings struct {
	command         string
	broadcasterOnly bool
	broadcaster     string // the channel, and its owner
	botID           string // the account that reads, clips and replies
}

// loadSettings has no defaults: two deployments sharing one channel must never
// answer the same command because one of them was left unset.
func loadSettings(getenv func(string) string) (settings, error) {
	cfg := settings{command: getenv("CLIP_COMMAND")}
	if !commandName.MatchString(cfg.command) {
		return settings{}, errors.New("CLIP_COMMAND must be ! followed by letters or digits")
	}
	switch getenv("CLIP_ALLOW") {
	case "everyone":
	case "broadcaster":
		cfg.broadcasterOnly = true
	default:
		return settings{}, errors.New("CLIP_ALLOW must be everyone or broadcaster")
	}
	cfg.broadcaster, cfg.botID = getenv("TWITCH_BROADCASTER_ID"), getenv("TWITCH_BOT_ID")
	if !userID.MatchString(cfg.broadcaster) || !userID.MatchString(cfg.botID) {
		return settings{}, errors.New("TWITCH_BROADCASTER_ID and TWITCH_BOT_ID must be numeric user ids")
	}
	if cfg.broadcaster == cfg.botID {
		return settings{}, errors.New("TWITCH_BOT_ID must be a different account from TWITCH_BROADCASTER_ID")
	}
	return cfg, nil
}

// routes serve the probes only. Liveness ignores the chat connection, so a
// pod that is reconnecting is not restarted.
func routes(ready func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /liveness", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })
	mux.HandleFunc("GET /readiness", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "not reading chat", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "ok")
	})
	return mux
}

func must(name string) string {
	v := os.Getenv(name)
	if v == "" {
		fmt.Fprintf(os.Stderr, "missing required env %s\n", name)
		os.Exit(2)
	}
	return v
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		c := &http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get("http://127.0.0.1:" + port + "/liveness")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadSettings(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	twitch := newTwitchClient(must("TWITCH_CLIENT_ID"), must("TWITCH_CLIENT_SECRET"), must("TWITCH_REFRESH_TOKEN"), cfg.broadcaster, cfg.botID, log)
	chat := &listener{
		url:    eventSubURL,
		twitch: twitch,
		onChat: newBot(cfg, twitch, log).handle,
		timing: defaultTiming,
		log:    log,
	}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           routes(chat.ready.Load),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go chat.run(ctx)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Info("clipbot started", "port", port, "command", cfg.command, "broadcaster_only", cfg.broadcasterOnly)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
