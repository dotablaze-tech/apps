package preflight_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
	"libs/go/blazebot/preflight"
)

const self = "999"

const features = `{"guilds":{"1":{
	"welcome":{"channel_id":"10","auto_role_ids":["20"]},
	"levels":{"levelup_channel_id":"11","tiers":[{"level":5,"role_id":"21","name":"Spark"}]},
	"live":{"role_id":"22"},
	"twitch":{"subscriptions":[{"login":"dotablaze","channel_id":"12","ping_role_id":"23"}]},
	"promo":{"enabled":true,"channel_id":"13","min_level":5},
	"audit":{"outputs":[{"channel_id":"14"}]}
}}}`

const all = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages | discordgo.PermissionEmbedLinks |
	discordgo.PermissionAttachFiles | discordgo.PermissionManageRoles | discordgo.PermissionViewAuditLogs |
	discordgo.PermissionMentionEveryone

// run reports what the module logs when the guild arrives with the bot's role
// holding perms at the given position.
func run(t *testing.T, cfg config.App, section string, perms int64, position int, edit func(*discordgo.Guild)) string {
	t.Helper()
	out := &bytes.Buffer{}
	guilds, err := config.ParseGuilds([]byte(section))
	if err != nil {
		t.Fatal(err)
	}
	state := discordgo.NewState()
	state.User = &discordgo.User{ID: self}
	router := bot.NewRouter(cfg, slog.New(slog.NewTextHandler(t.Output(), nil)))
	deps := bot.Deps{
		Discord: &bottest.FakeDiscord{}, State: state, Guilds: guilds, Cfg: cfg,
		Log: slog.New(slog.NewTextHandler(out, nil)),
	}
	if err := bot.InitModules(router, deps, preflight.New()); err != nil {
		t.Fatal(err)
	}
	g := &discordgo.Guild{
		ID: "1",
		Roles: []*discordgo.Role{
			{ID: "1", Name: "@everyone"},
			{ID: "50", Name: "Blazebot", Position: position, Permissions: perms},
			{ID: "20", Name: "Community", Position: 1},
			{ID: "21", Name: "Spark", Position: 2},
			{ID: "22", Name: "Live", Position: 3},
			{ID: "23", Name: "Livestream", Position: 4},
		},
		Members: []*discordgo.Member{{GuildID: "1", User: &discordgo.User{ID: self}, Roles: []string{"50"}}},
	}
	for _, id := range []string{"10", "11", "12", "13", "14"} {
		g.Channels = append(g.Channels, &discordgo.Channel{ID: id, Name: "c" + id, Type: discordgo.ChannelTypeGuildText})
	}
	if edit != nil {
		edit(g)
	}
	// discordgo fills these in before caching a guild.
	for _, c := range g.Channels {
		c.GuildID = g.ID
	}
	event := &discordgo.GuildCreate{Guild: g}
	if err := state.OnInterface(&discordgo.Session{StateEnabled: true}, event); err != nil {
		t.Fatal(err)
	}
	router.Dispatch(t.Context(), event)
	// A reconnect announces the guild again; the list is not repeated.
	router.Dispatch(t.Context(), event)
	if n := strings.Count(out.String(), "\n"); n > 1 {
		t.Fatalf("logged %d lines: %s", n, out)
	}
	return out.String()
}

var twitch = config.App{TwitchClientID: "id", TwitchClientSecret: "secret"}

func check(t *testing.T, got string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("log lacks %q: %s", w, got)
		}
	}
	for _, n := range not {
		if strings.Contains(got, n) {
			t.Errorf("log has %q: %s", n, got)
		}
	}
}

func TestNothingMissing(t *testing.T) {
	got := run(t, twitch, features, all, 10, nil)
	check(t, got, []string{"level=INFO"}, []string{"level=WARN"})
}

func TestMissingPermissionsAreListedPerFeature(t *testing.T) {
	got := run(t, twitch, features, discordgo.PermissionViewChannel, 10, nil)
	check(t, got, []string{
		"level=WARN",
		"welcome: #c10: Send Messages, Embed Links, Attach Files",
		"levels: #c11: Send Messages, Embed Links, Attach Files",
		"twitch: #c12: Send Messages, Embed Links, Attach Files",
		"twitch: #c12: cannot ping @Livestream",
		"promo: #c13: Send Messages",
		"audit: #c14: Send Messages, Embed Links",
		"audit: View Audit Log",
		"welcome, levels, live: Manage Roles",
	}, []string{"is not below"})
}

func TestRolesAtOrAboveTheBotAreListed(t *testing.T) {
	got := run(t, twitch, features, all, 2, nil)
	check(t, got, []string{
		"levels: @Spark is not below the bot's highest role",
		"live: @Live is not below",
	}, []string{"@Community", "Manage Roles"})
}

func TestChannelOverwritesCount(t *testing.T) {
	got := run(t, twitch, features, all, 10, func(g *discordgo.Guild) {
		g.Channels[0].PermissionOverwrites = []*discordgo.PermissionOverwrite{{
			ID: "50", Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionAttachFiles,
		}}
		g.Channels = g.Channels[:4]
	})
	check(t, got, []string{"welcome: #c10: Attach Files", "audit: channel 14 is not in this server"}, nil)
}

func TestMentionableRoleNeedsNoMentionEveryone(t *testing.T) {
	got := run(t, twitch, features, all&^discordgo.PermissionMentionEveryone, 10, func(g *discordgo.Guild) {
		g.Roles[5].Mentionable = true
	})
	check(t, got, []string{"level=INFO"}, []string{"cannot ping"})
}

func TestFeaturesThatAreOffNeedNothing(t *testing.T) {
	off := `{"guilds":{"1":{
		"levels":{"levelup_channel_id":"11","shadow":true,"tiers":[{"level":5,"role_id":"21"}]},
		"twitch":{"subscriptions":[{"login":"dotablaze","channel_id":"12"}]},
		"promo":{"enabled":false,"channel_id":"13","min_level":5}
	}}}`
	got := run(t, config.App{}, off, 0, 10, nil)
	if got != "" {
		t.Fatalf("logged %s", got)
	}
}

// A thread takes its parent's permissions, and sending there is its own one.
func TestThreadTargetsUseTheParent(t *testing.T) {
	section := `{"guilds":{"1":{"promo":{"enabled":true,"channel_id":"30","min_level":5}}}}`
	got := run(t, twitch, section, all, 10, func(g *discordgo.Guild) {
		g.Threads = []*discordgo.Channel{{ID: "30", Name: "clips", ParentID: "10", Type: discordgo.ChannelTypeGuildPublicThread}}
	})
	check(t, got, []string{"promo: #clips: Send Messages in Threads"}, []string{"View Channel"})
}

func TestGuildOutsideTheAllowlistIsNotChecked(t *testing.T) {
	if got := run(t, config.App{WhitelistedGuilds: []string{"2"}}, features, 0, 10, nil); got != "" {
		t.Fatalf("logged %s", got)
	}
}
