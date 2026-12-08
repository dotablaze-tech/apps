package bot_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func router(whitelist ...string) *bot.Router {
	return bot.NewRouter(config.App{WhitelistedGuilds: whitelist}, quiet())
}

func TestDispatchDeliversTypedEvents(t *testing.T) {
	r := router()
	var got []string
	bot.On(r, func(_ context.Context, e *discordgo.GuildMemberAdd) { got = append(got, "first "+e.User.ID) })
	bot.On(r, func(_ context.Context, e *discordgo.GuildMemberAdd) { got = append(got, "second "+e.User.ID) })
	bot.On(r, func(context.Context, *discordgo.GuildMemberRemove) { got = append(got, "wrong type") })

	r.Dispatch(context.Background(), &discordgo.GuildMemberAdd{
		Member: &discordgo.Member{GuildID: "1", User: &discordgo.User{ID: "u"}},
	})

	if !reflect.DeepEqual(got, []string{"first u", "second u"}) {
		t.Fatalf("got %q", got)
	}
}

// Each case is a different way discordgo carries the guild ID.
func TestDispatchEnforcesGuildAllowlist(t *testing.T) {
	events := map[string]func(guild string) any{
		"own field":       func(g string) any { return &discordgo.GuildBanAdd{GuildID: g} },
		"embedded":        func(g string) any { return &discordgo.MessageCreate{Message: &discordgo.Message{GuildID: g}} },
		"twice embedded":  func(g string) any { return &discordgo.GuildRoleCreate{GuildRole: &discordgo.GuildRole{GuildID: g}} },
		"beside embedded": func(g string) any { return &discordgo.PresenceUpdate{GuildID: g} },
		"audit log":       func(g string) any { return &discordgo.GuildAuditLogEntryCreate{GuildID: g} },
		"interaction": func(g string) any {
			return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{GuildID: g, Type: discordgo.InteractionPing}}
		},
		"guild create": func(g string) any { return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: g}} },
		"guild update": func(g string) any { return &discordgo.GuildUpdate{Guild: &discordgo.Guild{ID: g}} },
		"guild delete": func(g string) any { return &discordgo.GuildDelete{Guild: &discordgo.Guild{ID: g}} },
	}
	for name, event := range events {
		t.Run(name, func(t *testing.T) {
			r := router("allowed")
			var delivered []any
			record := func(e any) { delivered = append(delivered, e) }
			bot.On(r, func(_ context.Context, e *discordgo.GuildBanAdd) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.MessageCreate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.GuildRoleCreate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.PresenceUpdate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.GuildAuditLogEntryCreate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.InteractionCreate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.GuildCreate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.GuildUpdate) { record(e) })
			bot.On(r, func(_ context.Context, e *discordgo.GuildDelete) { record(e) })

			r.Dispatch(context.Background(), event("other"))
			if len(delivered) != 0 {
				t.Fatal("event from a guild outside the allowlist was delivered")
			}
			r.Dispatch(context.Background(), event("allowed"))
			if len(delivered) != 1 {
				t.Fatalf("allowed guild: delivered %d", len(delivered))
			}
		})
	}
}

func TestDispatchPassesEventsWithoutGuild(t *testing.T) {
	r := router("allowed")
	var n int
	bot.On(r, func(context.Context, *discordgo.Ready) { n++ })
	bot.On(r, func(context.Context, *discordgo.MessageCreate) { n++ })

	r.Dispatch(context.Background(), &discordgo.Ready{})
	r.Dispatch(context.Background(), &discordgo.MessageCreate{Message: &discordgo.Message{}})
	r.Dispatch(context.Background(), &discordgo.MessageCreate{})

	if n != 3 {
		t.Fatalf("delivered %d of 3", n)
	}
}

// The raw envelope carries every guild's payload and no GuildID to filter on.
func TestDispatchDropsRawGatewayEnvelope(t *testing.T) {
	r := router("allowed")
	bot.On(r, func(context.Context, *discordgo.Event) { t.Fatal("raw envelope delivered") })
	r.Dispatch(context.Background(), &discordgo.Event{Type: "MESSAGE_CREATE"})
}

func TestDispatchRecoversPanics(t *testing.T) {
	r := router()
	var panics []any
	r.OnPanic = func(v any) { panics = append(panics, v) }
	var after bool
	bot.On(r, func(context.Context, *discordgo.Ready) { panic("boom") })
	bot.On(r, func(context.Context, *discordgo.Ready) { after = true })

	r.Dispatch(context.Background(), &discordgo.Ready{})

	if !after {
		t.Fatal("a panicking handler stopped the next one")
	}
	if !reflect.DeepEqual(panics, []any{"boom"}) {
		t.Fatalf("panics %v", panics)
	}
}

func command(guild, name string, kind discordgo.InteractionType) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		GuildID: guild,
		Type:    kind,
		Data:    discordgo.ApplicationCommandInteractionData{Name: name},
	}}
}

func TestCommandRoutingByName(t *testing.T) {
	r := router("allowed")
	var got []string
	handle := func(label string) func(context.Context, *discordgo.InteractionCreate) {
		return func(context.Context, *discordgo.InteractionCreate) { got = append(got, label) }
	}
	r.Command(&discordgo.ApplicationCommand{Name: "rank"}, handle("rank"))
	r.Command(&discordgo.ApplicationCommand{Name: "top"}, handle("top"))
	ctx := context.Background()

	r.Dispatch(ctx, command("allowed", "top", discordgo.InteractionApplicationCommand))
	r.Dispatch(ctx, command("allowed", "rank", discordgo.InteractionApplicationCommandAutocomplete))
	r.Dispatch(ctx, command("allowed", "unknown", discordgo.InteractionApplicationCommand))
	r.Dispatch(ctx, command("other", "rank", discordgo.InteractionApplicationCommand))
	r.Dispatch(ctx, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		GuildID: "allowed",
		Type:    discordgo.InteractionMessageComponent,
		Data:    discordgo.MessageComponentInteractionData{CustomID: "rank"},
	}})

	if !reflect.DeepEqual(got, []string{"top", "rank"}) {
		t.Fatalf("got %q", got)
	}
}

func TestCommandRejectsDuplicateName(t *testing.T) {
	r := router()
	r.Command(&discordgo.ApplicationCommand{Name: "rank"}, nil)
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for duplicate command")
		}
	}()
	r.Command(&discordgo.ApplicationCommand{Name: "rank"}, nil)
}

func registeredGuilds(d *bottest.FakeDiscord) []string {
	var out []string
	for _, c := range d.CallsTo("ApplicationCommandBulkOverwrite") {
		out = append(out, c.Args[1].(string))
	}
	return out
}

func TestRegisterCommandsPerAllowedGuild(t *testing.T) {
	r := router("1", "2")
	r.Command(&discordgo.ApplicationCommand{Name: "rank"}, nil)
	d := &bottest.FakeDiscord{}
	if err := r.RegisterCommands(d, "app"); err != nil {
		t.Fatal(err)
	}
	if got := registeredGuilds(d); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("guilds %q", got)
	}
	call := d.Calls[0]
	cmds := call.Args[2].([]*discordgo.ApplicationCommand)
	if call.Args[0] != "app" || len(cmds) != 1 || cmds[0].Name != "rank" {
		t.Fatalf("call %+v", call)
	}
}

func TestRegisterCommandsGloballyWithoutAllowlist(t *testing.T) {
	d := &bottest.FakeDiscord{}
	if err := router().RegisterCommands(d, "app"); err != nil {
		t.Fatal(err)
	}
	if got := registeredGuilds(d); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("guilds %q", got)
	}
	// Discord rejects a null body; clearing commands needs an empty array.
	if cmds := d.Calls[0].Args[2].([]*discordgo.ApplicationCommand); cmds == nil {
		t.Fatal("commands must be a non-nil empty slice")
	}
}

func TestRegisterCommandsTriesEveryGuild(t *testing.T) {
	boom := errors.New("missing access")
	d := &bottest.FakeDiscord{Errs: map[string]error{"ApplicationCommandBulkOverwrite": boom}}
	err := router("1", "2").RegisterCommands(d, "app")
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if got := registeredGuilds(d); len(got) != 2 {
		t.Fatalf("guilds %q", got)
	}
}

func TestHandlerFeedsDispatch(t *testing.T) {
	r := router()
	var n int
	bot.On(r, func(context.Context, *discordgo.Ready) { n++ })
	h := r.Handler(context.Background())
	h(nil, &discordgo.Ready{})
	if n != 1 {
		t.Fatal("event not dispatched")
	}
	// AddHandler silently ignores a func whose type it does not recognise.
	if _, ok := any(h).(func(*discordgo.Session, interface{})); !ok {
		t.Fatalf("handler type %T", h)
	}
}

func TestIntents(t *testing.T) {
	for _, want := range []discordgo.Intent{
		discordgo.IntentGuilds, discordgo.IntentGuildMembers, discordgo.IntentGuildPresences,
		discordgo.IntentGuildMessages, discordgo.IntentMessageContent, discordgo.IntentGuildModeration,
	} {
		if bot.Intents&want == 0 {
			t.Errorf("missing intent %d", want)
		}
	}
	if bot.Intents != 1|2|4|256|512|32768 {
		t.Errorf("unexpected extra intents: %d", bot.Intents)
	}
}

func TestDispatchDropsGuildlessInteractions(t *testing.T) {
	r := bot.NewRouter(config.App{}, slog.New(slog.DiscardHandler))
	var ran bool
	r.Command(&discordgo.ApplicationCommand{Name: "x"}, func(context.Context, *discordgo.InteractionCreate) { ran = true })
	r.Dispatch(context.Background(), command("", "x", discordgo.InteractionApplicationCommand))
	r.Stop()
	if ran {
		t.Fatal("a DM interaction reached the command")
	}
}

// discordgo starts each handler on its own goroutine, so one can arrive after
// the gateway closed and Stop began; it must not run against a closed database.
func TestStopWaitsForHandlersAndDropsLaterDispatches(t *testing.T) {
	r := bot.NewRouter(config.App{}, slog.New(slog.DiscardHandler))
	entered, release := make(chan struct{}, 2), make(chan struct{})
	bot.On(r, func(context.Context, *discordgo.GuildCreate) {
		entered <- struct{}{}
		<-release
	})
	event := &discordgo.GuildCreate{Guild: &discordgo.Guild{}}
	go r.Dispatch(context.Background(), event)
	<-entered

	stopped := make(chan struct{})
	go func() {
		r.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop returned while a handler was running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-stopped

	r.Dispatch(context.Background(), event)
	if len(entered) != 0 {
		t.Fatal("a Dispatch after Stop ran its handler")
	}
}
