package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/config"
)

// Deps is what the core hands each module at Init.
type Deps struct {
	Discord Discord
	// State is discordgo's cache, updated before handlers run. It may hold
	// guilds outside the allowlist. Take its lock when reading fields of the
	// values it returns.
	State *discordgo.State
	// DB has search_path set to the blazebot schema. It is nil in tests that
	// do not supply one, so keep SQL behind a small interface the module owns.
	DB     *sql.DB
	Guilds *config.Guilds
	Cfg    config.App
	// Log already carries the module name.
	Log *slog.Logger
	// Now is the clock to use, so tests can control time.
	Now func() time.Time
}

// Module is one feature of the bot.
type Module interface {
	Name() string
	// Init registers event handlers and commands. It runs before the gateway
	// opens, so it must not call Discord. An error stops the bot booting.
	Init(r *Router, d Deps) error
}

// Runner is implemented by a Module that also has a background loop.
type Runner interface {
	// Run starts once the gateway is open and must return soon after ctx is
	// cancelled. Guild state may still be arriving when it starts.
	Run(ctx context.Context) error
}

// InitModules initialises modules in order, stopping at the first error.
func InitModules(r *Router, d Deps, modules ...Module) error {
	for _, m := range modules {
		deps := d
		deps.Log = d.Log.With("module", m.Name())
		if err := m.Init(r, deps); err != nil {
			return fmt.Errorf("init module %s: %w", m.Name(), err)
		}
	}
	return nil
}

// StartRunners starts every module that is a Runner and returns a function
// that blocks until all of them have returned. A Runner that fails or panics
// is logged and not restarted; the rest of the bot keeps running.
func StartRunners(ctx context.Context, log *slog.Logger, modules ...Module) (wait func()) {
	var wg sync.WaitGroup
	for _, m := range modules {
		runner, ok := m.(Runner)
		if !ok {
			continue
		}
		log := log.With("module", m.Name())
		wg.Go(func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("runner panic", "panic", v, "stack", string(debug.Stack()))
				}
			}()
			err := runner.Run(ctx)
			if err != nil && (ctx.Err() == nil || !errors.Is(err, ctx.Err())) {
				log.Error("runner stopped", "error", err)
			}
		})
	}
	return wg.Wait
}
