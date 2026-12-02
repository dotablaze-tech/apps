// Command blazebot is the Discord bot. `blazebot healthcheck` probes a running
// instance.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/api"
	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
	"libs/go/blazebot/levels"
	"libs/go/blazebot/ping"
	"libs/go/blazebot/store"
	"libs/go/blazebot/welcome"
)

// modules lists the bot's features; a new feature is added here.
func modules() []bot.Module {
	return []bot.Module{
		ping.New(),
		welcome.New(),
		levels.New(),
	}
}

func run(ctx context.Context, cfg config.App, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Probes are served first so that a slow database or migration does not
	// fail liveness.
	health := api.New(log)
	ln, err := net.Listen("tcp", ":"+cfg.APIPort)
	if err != nil {
		return fmt.Errorf("api listen: %w", err)
	}
	// The API outlives ctx so probes keep answering during shutdown.
	apiCtx, stopAPI := context.WithCancel(context.Background())
	apiDone := make(chan struct{})
	apiFailed := make(chan error, 1)
	go func() {
		defer close(apiDone)
		if err := health.Serve(apiCtx, ln); err != nil {
			apiFailed <- err
		}
	}()
	defer func() {
		stopAPI()
		<-apiDone
	}()

	guilds, err := loadGuilds(cfg.GuildConfigFile, log)
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := store.Migrate(ctx, db); err != nil {
		return err
	}
	health.SetDB(db)

	sess, err := discordgo.New("Bot " + cfg.BotToken)
	if err != nil {
		return fmt.Errorf("discord session: %w", err)
	}
	sess.Identify.Intents = bot.Intents
	sess.StateEnabled = true
	// Modules that need message history keep their own.
	sess.State.MaxMessageCount = 0

	router := bot.NewRouter(cfg, log)
	features := modules()
	deps := bot.Deps{
		Discord: sess,
		State:   sess.State,
		DB:      db,
		Guilds:  guilds,
		Cfg:     cfg,
		Log:     log,
		Now:     time.Now,
	}
	if err := bot.InitModules(router, deps, features...); err != nil {
		return err
	}
	bot.On(router, health.OnReady)
	// discordgo's State only knows members it has seen, so GuildMemberUpdate
	// would carry no BeforeUpdate for offline members in large guilds. Asking
	// for the full member list once per guild fills the cache.
	bot.On(router, func(_ context.Context, g *discordgo.GuildCreate) {
		if err := sess.RequestGuildMembers(g.ID, "", 0, "", false); err != nil {
			log.Warn("request guild members", "guild", g.ID, "error", err)
		}
	})
	sess.AddHandler(router.Handler(ctx))

	if err := sess.Open(); err != nil {
		return fmt.Errorf("open discord gateway: %w", err)
	}
	defer func() {
		if err := sess.Close(); err != nil {
			log.Error("close discord session", "error", err)
		}
		// Handlers still running would write to a closed database.
		router.Wait()
	}()

	appID, err := applicationID(sess.State)
	if err != nil {
		return err
	}
	// Not fatal: one guild that refuses (the bot not yet invited, say) must
	// not take the bot down everywhere else.
	if err := router.RegisterCommands(sess, appID); err != nil {
		log.Error("register commands", "error", err)
	}
	wait := bot.StartRunners(ctx, log, features...)
	log.Info("blazebot online", "mode", cfg.Mode)

	var failure error
	select {
	case <-ctx.Done():
	case err := <-apiFailed:
		failure = fmt.Errorf("api server: %w", err)
	}
	log.Info("blazebot shutting down")
	cancel()
	wait()
	return failure
}

func applicationID(state *discordgo.State) (string, error) {
	state.RLock()
	defer state.RUnlock()
	if state.User == nil {
		return "", errors.New("gateway did not send READY")
	}
	return state.User.ID, nil
}

// loadGuilds tolerates a missing file only at the default path, which does not
// exist on a developer machine.
func loadGuilds(path string, log *slog.Logger) (*config.Guilds, error) {
	guilds, err := config.LoadGuilds(path)
	if errors.Is(err, fs.ErrNotExist) && path == config.DefaultGuildConfigFile {
		log.Warn("no guild config file; per-guild features are off", "path", path)
		return &config.Guilds{}, nil
	}
	return guilds, err
}

// The distroless runtime image has no shell, curl or wget, so the container
// HEALTHCHECK re-invokes the binary itself.
func runHealthcheck(ctx context.Context, port string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/liveness", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("liveness returned %d", resp.StatusCode)
	}
	return nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		// Not config.Load: the probe needs only the port.
		port := os.Getenv("API_PORT")
		if port == "" {
			port = "8080"
		}
		if err := runHealthcheck(context.Background(), port); err != nil {
			os.Exit(1)
		}
		return
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		log.Error("configuration", "error", err)
		os.Exit(1)
	}
	if cfg.Debug {
		log = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("blazebot stopped", "error", err)
		os.Exit(1)
	}
}
