package bottest

import (
	"database/sql"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
)

// Options configures a Gateway. The zero value allows every guild, has no
// guild config and no database.
type Options struct {
	Cfg config.App
	// GuildsJSON is the guild config file content.
	GuildsJSON string
	DB         *sql.DB
}

// Gateway is a Router wired to a FakeDiscord, standing in for the live
// gateway. Send delivers an event synchronously.
type Gateway struct {
	Router  *bot.Router
	Discord *FakeDiscord
	// Deps is what the modules were initialised with.
	Deps bot.Deps

	t   testing.TB
	mu  sync.Mutex
	now time.Time
}

// NewGateway initialises modules with default Options.
func NewGateway(t testing.TB, modules ...bot.Module) *Gateway {
	t.Helper()
	return NewGatewayWith(t, Options{}, modules...)
}

// NewGatewayWith initialises modules, failing the test if one errors. A
// handler panic during Send also fails the test.
func NewGatewayWith(t testing.TB, o Options, modules ...bot.Module) *Gateway {
	t.Helper()
	guilds := &config.Guilds{}
	if o.GuildsJSON != "" {
		parsed, err := config.ParseGuilds([]byte(o.GuildsJSON))
		if err != nil {
			t.Fatal(err)
		}
		guilds = parsed
	}
	log := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelDebug}))
	g := &Gateway{
		Router:  bot.NewRouter(o.Cfg, log),
		Discord: &FakeDiscord{},
		t:       t,
		now:     time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}
	g.Router.OnPanic = func(v any) { t.Errorf("handler panic: %v", v) }
	g.Deps = bot.Deps{
		Discord: g.Discord,
		State:   discordgo.NewState(),
		DB:      o.DB,
		Guilds:  guilds,
		Cfg:     o.Cfg,
		Log:     log,
		Now:     g.Now,
	}
	if err := bot.InitModules(g.Router, g.Deps, modules...); err != nil {
		t.Fatal(err)
	}
	return g
}

// Now is the gateway's clock. It only moves with Advance.
func (g *Gateway) Now() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.now
}

// Advance moves the clock forward by d.
func (g *Gateway) Advance(d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = g.now.Add(d)
}

// Send applies event to the state cache, as discordgo does, then dispatches
// it. Handlers have finished when Send returns.
func (g *Gateway) Send(event any) {
	g.t.Helper()
	setGuildIDs(event)
	// A cache miss, such as an update for a member never added, is normal.
	_ = g.Deps.State.OnInterface(&discordgo.Session{StateEnabled: true}, event)
	g.Router.Dispatch(g.t.Context(), event)
}

// Discord omits guild_id on objects nested in a guild payload; discordgo
// fills it in before caching them.
func setGuildIDs(event any) {
	var guild *discordgo.Guild
	switch e := event.(type) {
	case *discordgo.GuildCreate:
		guild = e.Guild
	case *discordgo.GuildUpdate:
		guild = e.Guild
	}
	if guild == nil {
		return
	}
	for _, c := range guild.Channels {
		c.GuildID = guild.ID
	}
	for _, m := range guild.Members {
		m.GuildID = guild.ID
	}
	for _, v := range guild.VoiceStates {
		v.GuildID = guild.ID
	}
}
