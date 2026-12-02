package live_test

import (
	"errors"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
	"libs/go/blazebot/live"
)

const guilds = `{"guilds":{"1":{"live":{"role_id":"live"}},"2":{"live":{"role_id":"live"}},"3":{}}}`

var (
	joined    = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	streaming = &discordgo.Activity{Name: "Twitch", Type: discordgo.ActivityTypeStreaming}
	playing   = &discordgo.Activity{Name: "Fortnite", Type: discordgo.ActivityTypeGame}
)

func member(id string, roles ...string) *discordgo.Member {
	return &discordgo.Member{User: &discordgo.User{ID: id}, Roles: roles, JoinedAt: joined}
}

func botMember(id string, roles ...string) *discordgo.Member {
	m := member(id, roles...)
	m.User.Bot = true
	return m
}

func presence(userID string, activities ...*discordgo.Activity) *discordgo.Presence {
	return &discordgo.Presence{User: &discordgo.User{ID: userID}, Status: discordgo.StatusOnline, Activities: activities}
}

func update(guildID, userID string, activities ...*discordgo.Activity) *discordgo.PresenceUpdate {
	return &discordgo.PresenceUpdate{GuildID: guildID, Presence: *presence(userID, activities...)}
}

func guildCreate(id string, members []*discordgo.Member, presences ...*discordgo.Presence) *discordgo.GuildCreate {
	return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: id, Members: members, Presences: presences}}
}

// setup returns a gateway whose guild 1 holds members, none of them online.
func setup(t *testing.T, members ...*discordgo.Member) *bottest.Gateway {
	t.Helper()
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"1", "3"}},
		GuildsJSON: guilds,
	}, live.New())
	for _, m := range members {
		m.GuildID = "1"
	}
	// An empty guild first, so that seeding members changes no roles.
	gw.Send(guildCreate("1", nil))
	for _, m := range members {
		if err := gw.Deps.State.MemberAdd(m); err != nil {
			t.Fatal(err)
		}
	}
	return gw
}

func wantCalls(t *testing.T, gw *bottest.Gateway, want ...string) {
	t.Helper()
	var got []string
	for _, c := range gw.Discord.Calls {
		s := c.Method
		for _, a := range c.Args {
			s += " " + a.(string)
		}
		got = append(got, s)
	}
	if len(got) != len(want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("calls %q, want %q", got, want)
		}
	}
}

func TestStreamingAddsTheRole(t *testing.T) {
	gw := setup(t, member("u", "other"))
	gw.Send(update("1", "u", playing, streaming))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live")
}

func TestStoppingRemovesOnlyTheLiveRole(t *testing.T) {
	gw := setup(t, member("u", "other", "live"))
	gw.Send(update("1", "u", playing))

	wantCalls(t, gw, "GuildMemberRoleRemove 1 u live")
}

func TestGoingOfflineRemovesTheRole(t *testing.T) {
	gw := setup(t, member("u", "live"))
	e := update("1", "u")
	e.Status = discordgo.StatusOffline
	gw.Send(e)

	wantCalls(t, gw, "GuildMemberRoleRemove 1 u live")
}

func TestNothingToChange(t *testing.T) {
	gw := setup(t, member("streamer", "live"), member("idle", "other"))
	gw.Send(update("1", "streamer", streaming))
	gw.Send(update("1", "idle", playing))

	wantCalls(t, gw)
}

// The cache only learns of a role change when Discord echoes it back, which can
// be after the next presence update.
func TestQuickStopBeforeTheMemberUpdateStillRemoves(t *testing.T) {
	gw := setup(t, member("u"))
	gw.Send(update("1", "u", streaming))
	gw.Send(update("1", "u", streaming))
	gw.Send(update("1", "u"))
	gw.Send(update("1", "u"))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live", "GuildMemberRoleRemove 1 u live")
}

func memberUpdate(userID string, roles ...string) *discordgo.GuildMemberUpdate {
	m := member(userID, roles...)
	m.GuildID = "1"
	return &discordgo.GuildMemberUpdate{Member: m}
}

// The role is entirely the bot's: hand edits are put back at once.
func TestHandEditsAreReverted(t *testing.T) {
	gw := setup(t, member("streamer"), member("idle"))
	gw.Send(update("1", "streamer", streaming))
	gw.Send(memberUpdate("streamer", "live"))
	gw.Discord.Reset()

	gw.Send(memberUpdate("streamer"))
	gw.Send(memberUpdate("idle", "live"))
	// Unrelated edits change nothing.
	gw.Send(memberUpdate("idle", "other"))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 streamer live", "GuildMemberRoleRemove 1 idle live")
}

func TestRejoiningWhileStreamingGetsTheRoleAgain(t *testing.T) {
	gw := setup(t, member("u"))
	gw.Send(update("1", "u", streaming))
	m := member("u")
	m.GuildID = "1"
	gw.Send(&discordgo.GuildMemberRemove{Member: m})
	gw.Discord.Reset()
	again := member("u")
	again.GuildID = "1"
	gw.Send(&discordgo.GuildMemberAdd{Member: again})

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live")
}

func TestAFailedChangeIsTriedAgain(t *testing.T) {
	gw := setup(t, member("u"))
	gw.Discord.Errs = map[string]error{"GuildMemberRoleAdd": errors.New("missing permissions")}
	gw.Send(update("1", "u", streaming))
	gw.Discord.Errs = nil
	gw.Send(update("1", "u", streaming))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live", "GuildMemberRoleAdd 1 u live")
}

func TestBotsAreSkipped(t *testing.T) {
	gw := setup(t, botMember("b"), botMember("c", "live"))
	gw.Send(update("1", "b", streaming))
	gw.Send(update("1", "c"))

	wantCalls(t, gw)
}

// The cache builds a bare entry, without roles or the bot flag, for someone
// first seen through a presence update.
func TestBareMemberIsLeftUntilTheMemberListArrives(t *testing.T) {
	gw := setup(t)
	gw.Send(update("1", "u", streaming))

	wantCalls(t, gw)
}

// Large guilds send offline members after GuildCreate, in chunks.
func TestMemberChunksAreReconciled(t *testing.T) {
	gw := setup(t)
	gw.Send(guildCreate("1", []*discordgo.Member{member("on", "live")}, presence("on", streaming)))
	gw.Send(&discordgo.GuildMembersChunk{GuildID: "1", Members: []*discordgo.Member{
		member("offline", "live"), member("idle"), botMember("bot", "live"),
	}})

	wantCalls(t, gw, "GuildMemberRoleRemove 1 offline live")
}

func TestGuildOutsideTheAllowlistIsIgnored(t *testing.T) {
	gw := setup(t)
	gw.Send(guildCreate("2", []*discordgo.Member{member("u", "live"), member("v")}, presence("v", streaming)))
	gw.Send(update("2", "v", streaming))

	wantCalls(t, gw)
}

func TestGuildWithoutTheSectionIsIgnored(t *testing.T) {
	gw := setup(t)
	gw.Send(guildCreate("3", []*discordgo.Member{member("v")}, presence("v", streaming)))
	gw.Send(update("3", "v", streaming))

	wantCalls(t, gw)
}

func TestGuildCreateReconciles(t *testing.T) {
	gw := setup(t)
	gw.Send(guildCreate("1",
		[]*discordgo.Member{
			member("stale", "other", "live"),
			member("started"),
			member("ongoing", "live"),
			member("offline", "live"),
			member("idle", "other"),
			botMember("bot", "live"),
		},
		presence("stale", playing),
		presence("started", streaming),
		presence("ongoing", streaming),
		presence("idle"),
	))

	wantCalls(t, gw,
		"GuildMemberRoleRemove 1 stale live",
		"GuildMemberRoleAdd 1 started live",
		"GuildMemberRoleRemove 1 offline live",
	)
}

// A reconnect brings fresh member data, which beats what we did before it.
func TestGuildCreateForgetsEarlierChanges(t *testing.T) {
	gw := setup(t, member("u"))
	gw.Send(update("1", "u", streaming))
	gw.Discord.Reset()
	gw.Send(guildCreate("1", []*discordgo.Member{member("u")}, presence("u", streaming)))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live")
}
