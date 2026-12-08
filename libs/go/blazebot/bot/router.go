package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
	"sync"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/config"
)

type handler func(ctx context.Context, event any)

// Router delivers gateway events to the handlers modules registered, dropping
// events from guilds outside the allowlist.
//
// Register with On and Command only during Module.Init: registration is not
// safe to run concurrently with Dispatch.
type Router struct {
	// OnPanic, when set, is told about each recovered handler panic.
	OnPanic func(value any)

	cfg      config.App
	log      *slog.Logger
	handlers map[reflect.Type][]handler
	commands []*discordgo.ApplicationCommand
	byName   map[string]func(context.Context, *discordgo.InteractionCreate)

	// mu orders each Dispatch's Add against Stop, so none starts once Stop
	// has begun waiting.
	mu       sync.Mutex
	stopped  bool
	inflight sync.WaitGroup
}

// NewRouter returns a Router enforcing cfg.WhitelistedGuilds.
func NewRouter(cfg config.App, log *slog.Logger) *Router {
	return &Router{
		cfg:      cfg,
		log:      log,
		handlers: map[reflect.Type][]handler{},
		commands: []*discordgo.ApplicationCommand{},
		byName:   map[string]func(context.Context, *discordgo.InteractionCreate){},
	}
}

// On registers fn for every event of type *T, for example
//
//	bot.On(r, func(ctx context.Context, e *discordgo.MessageCreate) { ... })
//
// Handlers of one event run one after another in registration order and share
// the event, so they must not modify it. Separate events are dispatched
// concurrently, in no guaranteed order, so handlers must be safe for that.
func On[T any](r *Router, fn func(ctx context.Context, e *T)) {
	t := reflect.TypeFor[*T]()
	r.handlers[t] = append(r.handlers[t], func(ctx context.Context, event any) { fn(ctx, event.(*T)) })
}

// Command registers an application command and the handler for its
// invocations and autocomplete requests, matched by name. It panics on a
// duplicate name. Component and modal interactions have no command name;
// handle those with On[discordgo.InteractionCreate].
//
// Discord expects a response within three seconds; send a deferred response
// first when the work may take longer.
func (r *Router) Command(cmd *discordgo.ApplicationCommand, fn func(ctx context.Context, i *discordgo.InteractionCreate)) {
	if _, dup := r.byName[cmd.Name]; dup {
		panic(fmt.Sprintf("bot: command %q registered twice", cmd.Name))
	}
	r.byName[cmd.Name] = fn
	r.commands = append(r.commands, cmd)
}

// Handler adapts Dispatch for discordgo's Session.AddHandler.
func (r *Router) Handler(ctx context.Context) func(*discordgo.Session, interface{}) {
	return func(_ *discordgo.Session, event interface{}) { r.Dispatch(ctx, event) }
}

// Dispatch runs the handlers for event, which must be a pointer to a discordgo
// event struct. Events carrying a guild ID outside the allowlist are dropped;
// events without one (Ready, direct messages) are delivered. A handler panic
// is recovered and logged.
//
// Ready and the state cache still list every guild the bot is in, so code
// iterating them must check config.App.GuildAllowed itself.
func (r *Router) Dispatch(ctx context.Context, event any) {
	if !r.enter() {
		return
	}
	defer r.inflight.Done()
	// discordgo also emits every payload as a raw *Event, which has no guild
	// ID to filter on and would carry disallowed guilds past the allowlist.
	if _, raw := event.(*discordgo.Event); raw {
		return
	}
	if id := guildID(event); id != "" && !r.cfg.GuildAllowed(id) {
		r.log.Debug("dropped event from guild outside allowlist", "event", fmt.Sprintf("%T", event), "guild", id)
		return
	}
	// The command goes first because of its response deadline.
	if i, ok := event.(*discordgo.InteractionCreate); ok {
		// Commands are guild-only features; a DM or user-install interaction
		// has no guild to check against the allowlist.
		if i.Interaction == nil || i.GuildID == "" {
			return
		}
		r.safe(event, func() { r.runCommand(ctx, i) })
	}
	for _, h := range r.handlers[reflect.TypeOf(event)] {
		r.safe(event, func() { h(ctx, event) })
	}
}

func (r *Router) runCommand(ctx context.Context, i *discordgo.InteractionCreate) {
	if i.Interaction == nil ||
		(i.Type != discordgo.InteractionApplicationCommand && i.Type != discordgo.InteractionApplicationCommandAutocomplete) {
		return
	}
	name := i.ApplicationCommandData().Name
	fn, ok := r.byName[name]
	if !ok {
		r.log.Warn("interaction for unknown command", "command", name)
		return
	}
	fn(ctx, i)
}

func (r *Router) safe(event any, fn func()) {
	defer func() {
		if v := recover(); v != nil {
			r.log.Error("handler panic", "event", fmt.Sprintf("%T", event), "panic", v, "stack", string(debug.Stack()))
			if r.OnPanic != nil {
				r.OnPanic(v)
			}
		}
	}()
	fn()
}

// enter counts a Dispatch in, unless Stop has been called. discordgo runs each
// handler on a goroutine of its own, which can start after the gateway is
// closed.
func (r *Router) enter() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	r.inflight.Add(1)
	return true
}

// Stop drops every later Dispatch and blocks until those in progress have
// returned. Call it after the gateway is closed, before closing what handlers
// use (the database).
func (r *Router) Stop() {
	r.mu.Lock()
	r.stopped = true
	r.mu.Unlock()
	r.inflight.Wait()
}

// RegisterCommands overwrites the application's commands with the registered
// ones: per guild when an allowlist is set, which takes effect at once,
// otherwise globally. Every guild is attempted; failures are joined.
func (r *Router) RegisterCommands(d Discord, appID string) error {
	guilds := r.cfg.WhitelistedGuilds
	if len(guilds) == 0 {
		guilds = []string{""}
	}
	var errs []error
	for _, g := range guilds {
		if _, err := d.ApplicationCommandBulkOverwrite(appID, g, r.commands); err != nil {
			errs = append(errs, fmt.Errorf("register commands for guild %q: %w", g, err))
		}
	}
	return errors.Join(errs...)
}

// guildID returns the guild an event belongs to, or "" when it has none.
func guildID(event any) string {
	// Guild lifecycle events name their guild ID, not GuildID.
	switch e := event.(type) {
	case *discordgo.GuildCreate:
		return idOf(e.Guild)
	case *discordgo.GuildUpdate:
		return idOf(e.Guild)
	case *discordgo.GuildDelete:
		return idOf(e.Guild)
	}
	v := reflect.ValueOf(event)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return ""
	}
	v = v.Elem()
	f, ok := v.Type().FieldByName("GuildID")
	if !ok || f.Type.Kind() != reflect.String {
		return ""
	}
	// Errors when the field sits behind a nil embedded struct.
	field, err := v.FieldByIndexErr(f.Index)
	if err != nil {
		return ""
	}
	return field.String()
}

func idOf(g *discordgo.Guild) string {
	if g == nil {
		return ""
	}
	return g.ID
}
