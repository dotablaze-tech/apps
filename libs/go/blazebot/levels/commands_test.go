package levels_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
)

const commandSection = `"levelup_channel_id":"ups","bot_channel_ids":["bots"]`

func command(channel, name string, options ...*discordgo.ApplicationCommandInteractionDataOption) *discordgo.InteractionCreate {
	if name == "stats" {
		name = "levels"
		options = []*discordgo.ApplicationCommandInteractionDataOption{{
			Name: "stats", Type: discordgo.ApplicationCommandOptionSubCommand,
		}}
	}
	return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:        "i",
		GuildID:   guild,
		ChannelID: channel,
		Type:      discordgo.InteractionApplicationCommand,
		Member:    &discordgo.Member{User: &discordgo.User{ID: user, Username: "caller", GlobalName: "The Caller"}},
		Data: discordgo.ApplicationCommandInteractionData{
			Name:    name,
			Options: options,
			Resolved: &discordgo.ApplicationCommandInteractionDataResolved{Users: map[string]*discordgo.User{
				"friend": {ID: "friend", Username: "friend_name"},
				"robot":  {ID: "robot", Username: "robot", Bot: true},
			}},
		},
	}}
}

func userOption(id string) *discordgo.ApplicationCommandInteractionDataOption {
	return &discordgo.ApplicationCommandInteractionDataOption{Name: "user", Type: discordgo.ApplicationCommandOptionUser, Value: id}
}

func pageOption(n int) *discordgo.ApplicationCommandInteractionDataOption {
	return &discordgo.ApplicationCommandInteractionDataOption{Name: "page", Type: discordgo.ApplicationCommandOptionInteger, Value: float64(n)}
}

func answer(t *testing.T, gw *bottest.Gateway, i *discordgo.InteractionCreate) *discordgo.InteractionResponseData {
	t.Helper()
	gw.Discord.Reset()
	gw.Send(i)
	calls := gw.Discord.CallsTo("InteractionRespond")
	if len(calls) != 1 {
		t.Fatalf("calls %+v", gw.Discord.Calls)
	}
	return calls[0].Args[1].(*discordgo.InteractionResponse).Data
}

func ephemeral(d *discordgo.InteractionResponseData) bool {
	return d.Flags&discordgo.MessageFlagsEphemeral != 0
}

func fields(e *discordgo.MessageEmbed) []string {
	var out []string
	for _, f := range e.Fields {
		out = append(out, f.Name+": "+f.Value)
	}
	return out
}

func TestRankShowsLevelProgressAndPosition(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	store.set(guild, "top", 100000)
	store.set(guild, user, 60986)

	got := answer(t, gw, command("chat", "rank"))

	if len(got.Embeds) != 1 || !ephemeral(got) {
		t.Fatalf("response %+v", got)
	}
	if title := got.Embeds[0].Title; title != "The Caller" {
		t.Fatalf("title %q", title)
	}
	want := []string{"Rank: #2", "Level: 28", "XP: 4,636 / 5,420", "Total XP: 60,986"}
	if f := fields(got.Embeds[0]); !slices.Equal(f, want) {
		t.Fatalf("fields %q, want %q", f, want)
	}
}

func TestRankOfAnotherMember(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	store.set(guild, "friend", 155)

	got := answer(t, gw, command("chat", "rank", userOption("friend")))

	want := []string{"Rank: #1", "Level: 1", "XP: 55 / 155", "Total XP: 155"}
	if got.Embeds[0].Title != "friend_name" || !slices.Equal(fields(got.Embeds[0]), want) {
		t.Fatalf("embed %q %q", got.Embeds[0].Title, fields(got.Embeds[0]))
	}
}

func TestRankWithNothingToShow(t *testing.T) {
	gw, _ := gateway(t, options{section: commandSection})
	for target, want := range map[string]string{
		"friend": "friend_name has not earned any XP yet.",
		"robot":  "Bots do not earn XP.",
	} {
		got := answer(t, gw, command("chat", "rank", userOption(target)))
		if got.Content != want || len(got.Embeds) != 0 || !ephemeral(got) {
			t.Errorf("%s: %+v", target, got)
		}
	}
}

func TestRepliesArePublicOnlyWhereBotChatterBelongs(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	store.set(guild, user, 100)
	for channel, public := range map[string]bool{"bots": true, "ups": true, "chat": false} {
		for _, name := range []string{"rank", "leaderboard"} {
			if got := answer(t, gw, command(channel, name)); ephemeral(got) == public {
				t.Errorf("/%s in %s: ephemeral %v", name, channel, ephemeral(got))
			}
		}
	}
}

func TestLeaderboardPagesTenAtATime(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	for i := 1; i <= 12; i++ {
		store.set(guild, fmt.Sprintf("m%02d", i), int64(100000-i*1000))
	}

	first := answer(t, gw, command("bots", "leaderboard")).Embeds[0]
	lines := strings.Split(first.Description, "\n")
	if len(lines) != 10 || lines[0] != "**#1** <@m01> · Level 34 · 99,000 XP" || !strings.HasPrefix(lines[9], "**#10** <@m10> ") {
		t.Fatalf("page 1:\n%s", first.Description)
	}
	if first.Title != "Leaderboard" || first.Footer.Text != "Page 1 of 2" {
		t.Fatalf("title %q footer %q", first.Title, first.Footer.Text)
	}

	second := answer(t, gw, command("bots", "leaderboard", pageOption(2))).Embeds[0]
	lines = strings.Split(second.Description, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "**#11** <@m11> ") || second.Footer.Text != "Page 2 of 2" {
		t.Fatalf("page 2 %q:\n%s", second.Footer.Text, second.Description)
	}

	past := answer(t, gw, command("bots", "leaderboard", pageOption(3)))
	if past.Content != "The leaderboard has 2 pages." || len(past.Embeds) != 0 {
		t.Fatalf("past the end: %+v", past)
	}
}

// A mention of someone the viewer's client does not know renders as a raw ID.
func TestLeaderboardNamesMembersWhoAreNotAround(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	gw.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild, Members: []*discordgo.Member{
		{User: &discordgo.User{ID: "here"}, JoinedAt: time.Unix(1, 0)},
	}}})
	store.set(guild, "here", 300)
	store.set(guild, "gone", 200)
	store.names["here"], store.names["gone"] = "present", "long_gone"

	got := answer(t, gw, command("bots", "leaderboard")).Embeds[0].Description

	want := "**#1** <@here> · Level 2 · 300 XP\n**#2** long\\_gone · Level 1 · 200 XP"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEmptyLeaderboard(t *testing.T) {
	gw, _ := gateway(t, options{section: commandSection})
	if got := answer(t, gw, command("bots", "leaderboard")); got.Content != "Nobody has earned XP yet." {
		t.Fatalf("response %+v", got)
	}
}

func TestStatsRequiresManageServerAndHandlesNilMember(t *testing.T) {
	gw, _ := gateway(t, options{section: commandSection})
	i := command("chat", "stats")
	i.Member.Permissions = discordgo.PermissionViewChannel
	got := answer(t, gw, i)
	if got.Content != "You need Manage Server to view level stats." || !ephemeral(got) {
		t.Fatalf("response %+v", got)
	}

	i = command("chat", "stats")
	i.Member = nil
	got = answer(t, gw, i)
	if got.Content != "You need Manage Server to view level stats." || !ephemeral(got) {
		t.Fatalf("nil member response %+v", got)
	}
}

func TestStatsReportsMonthlyTierShares(t *testing.T) {
	section := `"levelup_channel_id":"ups","tiers":[{"level":1,"role_id":"spark","name":"Spark"},{"level":3,"role_id":"blaze","name":"Blaze"}]`
	gw, store := gateway(t, options{section: section})
	now := gw.Now()
	store.setRecent(guild, "none", 0, now)
	store.setRecent(guild, "spark", 155, now.Add(-29*24*time.Hour))
	store.setRecent(guild, "cutoff", 155, now.Add(-30*24*time.Hour))
	store.setRecent(guild, "blaze", 1000, now)
	store.setRecent(guild, "old", 10000, now.Add(-31*24*time.Hour))
	if rows, err := store.AwardedSince(context.Background(), guild, now.Add(-30*24*time.Hour)); err != nil || len(rows) != 4 {
		t.Fatalf("fake cutoff rows %+v, err %v", rows, err)
	}

	i := command("ups", "stats")
	i.Member.Permissions = discordgo.PermissionManageGuild
	got := answer(t, gw, i)
	if !ephemeral(got) || len(got.Embeds) != 1 {
		t.Fatalf("response %+v", got)
	}
	want := []string{"Monthly chatters: 4", "No tier: 1 (25.0%)", "Spark: 2 (50.0%)", "Blaze: 1 (25.0%)", "Highest tier: 1"}
	if f := fields(got.Embeds[0]); !slices.Equal(f, want) {
		t.Fatalf("fields %q, want %q", f, want)
	}
}

func TestStatsWithZeroMonthlyChatters(t *testing.T) {
	gw, _ := gateway(t, options{section: commandSection})
	i := command("chat", "stats")
	i.Member.Permissions = discordgo.PermissionManageGuild
	got := answer(t, gw, i)
	if !ephemeral(got) || got.Embeds[0].Fields[0].Value != "0" {
		t.Fatalf("response %+v", got)
	}
}

func TestCommandsWhereLevelsAreOff(t *testing.T) {
	gw, _ := gateway(t, options{section: commandSection})
	for _, name := range []string{"rank", "leaderboard"} {
		i := command("bots", name)
		i.GuildID = "2"
		got := answer(t, gw, i)
		if got.Content != "Levels are not enabled in this server." || !ephemeral(got) {
			t.Errorf("/%s: %+v", name, got)
		}
	}
}

func TestCommandsWhenTheDatabaseFails(t *testing.T) {
	gw, store := gateway(t, options{section: commandSection})
	store.err = errors.New("connection refused to 10.0.0.1")
	for _, name := range []string{"rank", "leaderboard"} {
		got := answer(t, gw, command("bots", name))
		if got.Content != "Levels are unavailable right now. Try again shortly." || !ephemeral(got) {
			t.Errorf("/%s: %+v", name, got)
		}
	}
}

func TestLevelCommandsAreRegistered(t *testing.T) {
	gw, _ := gateway(t, options{})
	if err := gw.Router.RegisterCommands(gw.Discord, "app"); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range gw.Discord.Calls[0].Args[2].([]*discordgo.ApplicationCommand) {
		names = append(names, c.Name)
		if c.Description == "" || c.Contexts == nil ||
			!slices.Equal(*c.Contexts, []discordgo.InteractionContextType{discordgo.InteractionContextGuild}) {
			t.Errorf("/%s must be described and server only: %+v", c.Name, c)
		}
		if c.Name == "levels" {
			if c.DefaultMemberPermissions == nil || *c.DefaultMemberPermissions != discordgo.PermissionManageGuild ||
				len(c.Options) != 1 || c.Options[0].Name != "stats" || c.Options[0].Type != discordgo.ApplicationCommandOptionSubCommand {
				t.Errorf("/levels must be Manage Server only with a stats subcommand: %+v", c)
			}
		}
	}
	if !slices.Equal(names, []string{"rank", "leaderboard", "levels"}) {
		t.Fatalf("commands %q", names)
	}
}
