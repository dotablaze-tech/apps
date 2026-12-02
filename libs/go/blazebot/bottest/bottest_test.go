package bottest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
)

type greeter struct{}

type greeterCfg struct {
	ChannelID string `json:"channel_id"`
}

func (greeter) Name() string { return "greeter" }

func (greeter) Init(r *bot.Router, d bot.Deps) error {
	bot.On(r, func(_ context.Context, e *discordgo.GuildMemberAdd) {
		var cfg greeterCfg
		if ok, err := d.Guilds.Section(e.GuildID, "greeter", &cfg); err != nil || !ok {
			return
		}
		_, _ = d.Discord.ChannelMessageSendComplex(cfg.ChannelID, &discordgo.MessageSend{
			Content: "hi " + e.User.ID + " " + d.Now().Format(time.TimeOnly),
		})
	})
	return nil
}

func join(guild, user string) *discordgo.GuildMemberAdd {
	return &discordgo.GuildMemberAdd{Member: &discordgo.Member{GuildID: guild, User: &discordgo.User{ID: user}}}
}

func TestGatewayDrivesAModule(t *testing.T) {
	gw := bottest.NewGatewayWith(t, bottest.Options{
		GuildsJSON: `{"guilds":{"1":{"greeter":{"channel_id":"c"}}}}`,
	}, greeter{})
	start := gw.Now()
	gw.Advance(time.Hour)
	if !gw.Deps.Now().Equal(start.Add(time.Hour)) {
		t.Fatal("clock did not advance")
	}

	gw.Send(join("1", "u"))
	gw.Send(join("2", "u"))

	calls := gw.Discord.Calls
	if len(calls) != 1 || calls[0].Method != "ChannelMessageSendComplex" || calls[0].Args[0] != "c" {
		t.Fatalf("calls %+v", calls)
	}
	want := "hi u " + start.Add(time.Hour).Format(time.TimeOnly)
	if got := calls[0].Args[1].(*discordgo.MessageSend).Content; got != want {
		t.Fatalf("content %q, want %q", got, want)
	}
	gw.Discord.Reset()
	if len(gw.Discord.Calls) != 0 {
		t.Fatal("reset kept calls")
	}
}

func TestGatewayAppliesAllowlist(t *testing.T) {
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"2"}},
		GuildsJSON: `{"guilds":{"1":{"greeter":{"channel_id":"c"}}}}`,
	}, greeter{})
	gw.Send(join("1", "u"))
	if len(gw.Discord.Calls) != 0 {
		t.Fatalf("calls %+v", gw.Discord.Calls)
	}
}

// discordgo updates its state cache before handlers run, which is how they get
// BeforeUpdate; the fake gateway has to do the same.
func TestGatewayUpdatesStateBeforeDispatch(t *testing.T) {
	gw := bottest.NewGateway(t)
	var before []string
	var cached int
	bot.On(gw.Router, func(_ context.Context, e *discordgo.GuildMemberUpdate) {
		if e.BeforeUpdate != nil {
			before = e.BeforeUpdate.Roles
		}
		if m, err := gw.Deps.State.Member("1", "u"); err == nil {
			cached = len(m.Roles)
		}
	})

	gw.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{
		ID:      "1",
		Members: []*discordgo.Member{{User: &discordgo.User{ID: "u"}, Roles: []string{"a"}}},
	}})
	gw.Send(&discordgo.GuildMemberUpdate{Member: &discordgo.Member{
		GuildID: "1", User: &discordgo.User{ID: "u"}, Roles: []string{"a", "b"},
	}})

	if len(before) != 1 || cached != 2 {
		t.Fatalf("before %q, cached %d", before, cached)
	}
}

func TestFakeDiscordReturnsConfiguredResults(t *testing.T) {
	d := &bottest.FakeDiscord{Latency: 42 * time.Millisecond}
	var _ bot.Discord = d

	if _, err := d.GuildMember("1", "u"); !errors.Is(err, bottest.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
	d.AddMember(&discordgo.Member{GuildID: "1", User: &discordgo.User{ID: "u"}, Nick: "n"})
	m, err := d.GuildMember("1", "u")
	if err != nil || m.Nick != "n" {
		t.Fatalf("member %+v %v", m, err)
	}

	a, err := d.ChannelMessageSendComplex("c", &discordgo.MessageSend{Content: "x"})
	if err != nil || a.ChannelID != "c" || a.Content != "x" || a.ID == "" {
		t.Fatalf("message %+v %v", a, err)
	}
	b, _ := d.ChannelMessageSendComplex("c", &discordgo.MessageSend{})
	if a.ID == b.ID {
		t.Fatal("message IDs must be unique")
	}
	ch, err := d.UserChannelCreate("u")
	if err != nil || ch.ID == "" {
		t.Fatalf("dm %+v %v", ch, err)
	}

	boom := errors.New("boom")
	d.Errs = map[string]error{"GuildMemberRoleAdd": boom}
	if err := d.GuildMemberRoleAdd("1", "u", "r"); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if err := d.GuildMemberRoleRemove("1", "u", "r"); err != nil {
		t.Fatal(err)
	}
	if d.HeartbeatLatency() != 42*time.Millisecond {
		t.Fatal("latency")
	}
	if n := len(d.CallsTo("GuildMemberRoleAdd")); n != 1 {
		t.Fatalf("a failed call is still recorded, got %d", n)
	}
}
