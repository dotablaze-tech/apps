// Command blazebot is the Discord bot. `blazebot healthcheck` probes a running
// instance and `blazebot import-mee6` copies MEE6's XP into the database.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/api"
	"libs/go/blazebot/audit"
	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
	"libs/go/blazebot/levels"
	"libs/go/blazebot/live"
	"libs/go/blazebot/ping"
	"libs/go/blazebot/preflight"
	"libs/go/blazebot/promo"
	"libs/go/blazebot/store"
	"libs/go/blazebot/twitch"
	"libs/go/blazebot/welcome"
)

// modules lists the bot's features; a new feature is added here.
func modules() []bot.Module {
	return []bot.Module{
		ping.New(),
		// Ahead of the features, so its report precedes their errors.
		preflight.New(),
		welcome.New(),
		levels.New(),
		twitch.New(),
		promo.New(),
		live.New(),
		audit.New(),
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
	requestMembers := func(guildID string) error {
		return sess.RequestGuildMembers(guildID, "", 0, "", false)
	}
	if err := register(router, deps, requestMembers, features...); err != nil {
		return err
	}
	bot.On(router, health.OnReady)
	health.SetGateway(func() bool {
		// discordgo sets DataReady after each acknowledged heartbeat and clears
		// it when the connection closes.
		sess.RLock()
		defer sess.RUnlock()
		return sess.DataReady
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
		router.Stop()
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

// register adds the core's member request and then every module's handlers.
func register(r *bot.Router, d bot.Deps, requestMembers func(guildID string) error, modules ...bot.Module) error {
	// discordgo's State only knows members it has seen, so GuildMemberUpdate
	// would carry no BeforeUpdate for offline members in large guilds. Asking
	// for the full member list once per guild fills the cache. It is registered
	// ahead of the modules because one event's handlers run in order, and a
	// module's slow reconcile would otherwise delay the request.
	bot.On(r, func(_ context.Context, g *discordgo.GuildCreate) {
		if err := requestMembers(g.ID); err != nil {
			d.Log.Warn("request guild members", "guild", g.ID, "error", err)
		}
	})
	return bot.InitModules(r, d, modules...)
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

const importUsage = "usage: blazebot import-mee6 --source-guild <id> --target-guild <id> [--dry-run] [--allow-decrease]"

func parseImportArgs(args []string) (levels.ImportRequest, error) {
	var req levels.ImportRequest
	flags := flag.NewFlagSet("import-mee6", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&req.Source, "source-guild", "", "")
	flags.StringVar(&req.Target, "target-guild", "", "")
	flags.BoolVar(&req.DryRun, "dry-run", false, "")
	flags.BoolVar(&req.AllowDecrease, "allow-decrease", false, "")
	if err := flags.Parse(args); err != nil {
		return levels.ImportRequest{}, fmt.Errorf("%w\n%s", err, importUsage)
	}
	// Parsing stops at a stray word, which would silently drop a later
	// --dry-run.
	if flags.NArg() > 0 {
		return levels.ImportRequest{}, fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), importUsage)
	}
	for _, id := range []string{req.Source, req.Target} {
		if _, err := strconv.ParseUint(id, 10, 64); err != nil {
			return levels.ImportRequest{}, fmt.Errorf("a guild ID is missing or not a number\n%s", importUsage)
		}
	}
	return req, nil
}

// runImport needs the database only; it never connects to Discord.
func runImport(ctx context.Context, args []string, source levels.Leaderboard, out io.Writer) error {
	req, err := parseImportArgs(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	// Dry runs too: they read member_xp, which may not exist yet.
	if err := store.Migrate(ctx, db); err != nil {
		return err
	}
	return levels.Import(ctx, source, levels.NewSQLStore(db), req, time.Now(), out)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "import-mee6" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		err := runImport(ctx, os.Args[2:], levels.NewMEE6(), os.Stdout)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "import-mee6:", err)
			os.Exit(1)
		}
		return
	}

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
