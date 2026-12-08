package live_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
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

// rewired lets a test change what the module is initialised with.
type rewired struct {
	bot.Module
	rewire func(*bot.Deps)
}

func (m rewired) Init(r *bot.Router, d bot.Deps) error {
	m.rewire(&d)
	return m.Module.Init(r, d)
}

// hooked runs before each role change reaches the fake.
type hooked struct {
	bot.Discord
	before func(guildID, userID string)
}

func (h hooked) GuildMemberRoleAdd(guildID, userID, roleID string, options ...discordgo.RequestOption) error {
	h.before(guildID, userID)
	return h.Discord.GuildMemberRoleAdd(guildID, userID, roleID, options...)
}

func (h hooked) GuildMemberRoleRemove(guildID, userID, roleID string, options ...discordgo.RequestOption) error {
	h.before(guildID, userID)
	return h.Discord.GuildMemberRoleRemove(guildID, userID, roleID, options...)
}

// setup returns a gateway whose guild 1 holds members, none of them online.
func setup(t *testing.T, members ...*discordgo.Member) *bottest.Gateway {
	t.Helper()
	return setupWith(t, live.New(), members...)
}

func setupWith(t *testing.T, module bot.Module, members ...*discordgo.Member) *bottest.Gateway {
	t.Helper()
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"1", "3"}},
		GuildsJSON: guilds,
	}, module)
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

// restError is the error discordgo returns for a response with this status.
func restError(status int) error {
	return &discordgo.RESTError{
		Request:  &http.Request{},
		Response: &http.Response{Status: http.StatusText(status), StatusCode: status},
	}
}

// No further event arrives for the member, so only the timer can retry.
func TestRunRetriesAFailedChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		module := live.New()
		live.SetInterval(module, time.Minute)
		gw := setupWith(t, module, member("streamer"), member("stopped", "live"))
		gw.Discord.Errs = map[string]error{
			"GuildMemberRoleAdd":    restError(http.StatusInternalServerError),
			"GuildMemberRoleRemove": errors.New("timeout"),
		}
		gw.Send(update("1", "streamer", streaming))
		gw.Send(update("1", "stopped"))
		gw.Discord.Errs = nil
		gw.Discord.Reset()

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- module.(bot.Runner).Run(ctx) }()
		// The runner is still going, so only the locked accessor is safe.
		wantChanges := func(want int) {
			t.Helper()
			synctest.Wait()
			adds, removes := len(gw.Discord.CallsTo("GuildMemberRoleAdd")), len(gw.Discord.CallsTo("GuildMemberRoleRemove"))
			if adds != want || removes != want {
				t.Fatalf("adds %d, removes %d, want %d of each", adds, removes, want)
			}
		}
		time.Sleep(time.Minute - time.Second)
		wantChanges(0)
		time.Sleep(2 * time.Second)
		wantChanges(1)
		// What succeeded is not repeated.
		time.Sleep(time.Minute)
		wantChanges(1)

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
		wantCalls(t, gw, "GuildMemberRoleAdd 1 streamer live", "GuildMemberRoleRemove 1 stopped live")
	})
}

func TestRunReconcilesEveryFiveMinutesAndOnlyAllowedGuilds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		module := live.New()
		gw := setupWith(t, module)
		gw.Send(guildCreate("2", []*discordgo.Member{member("elsewhere", "live")}))
		// Added behind the events' back, so only the timer can find it.
		stale := member("stale", "live")
		stale.GuildID = "1"
		if err := gw.Deps.State.MemberAdd(stale); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- module.(bot.Runner).Run(ctx) }()
		time.Sleep(5*time.Minute + time.Second)
		cancel()
		<-done

		wantCalls(t, gw, "GuildMemberRoleRemove 1 stale live")
	})
}

// A rate-limited call can sleep for a long time and must hold up nobody else.
func TestASlowChangeDoesNotBlockOtherMembers(t *testing.T) {
	var gw *bottest.Gateway
	module := rewired{live.New(), func(d *bot.Deps) {
		d.Discord = hooked{d.Discord, func(_, userID string) {
			if userID != "slow" {
				return
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				gw.Send(update("1", "quick", streaming))
			}()
			<-done
		}}
	}}
	gw = setupWith(t, module, member("slow"), member("quick"))
	gw.Send(update("1", "slow", streaming))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 quick live", "GuildMemberRoleAdd 1 slow live")
}

func TestStoppingWhileTheAddIsInFlightRemovesAfterwards(t *testing.T) {
	var gw *bottest.Gateway
	stopped := false
	module := rewired{live.New(), func(d *bot.Deps) {
		d.Discord = hooked{d.Discord, func(string, string) {
			if !stopped {
				stopped = true
				gw.Send(update("1", "u"))
			}
		}}
	}}
	gw = setupWith(t, module, member("u"))
	gw.Send(update("1", "u", streaming))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live", "GuildMemberRoleRemove 1 u live")
}

// A hand edit seen while a call is out is newer than what the call did.
func TestAHandEditDuringACallIsStillReverted(t *testing.T) {
	var gw *bottest.Gateway
	edited := false
	module := rewired{live.New(), func(d *bot.Deps) {
		d.Discord = hooked{d.Discord, func(string, string) {
			if !edited {
				edited = true
				gw.Send(memberUpdate("u"))
			}
		}}
	}}
	gw = setupWith(t, module, member("u"))
	gw.Send(update("1", "u", streaming))

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live", "GuildMemberRoleAdd 1 u live")
}

func TestARefusedChangeCoolsDownAndIsLoggedOnce(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var logs bytes.Buffer
			module := rewired{live.New(), func(d *bot.Deps) { d.Log = slog.New(slog.NewTextHandler(&logs, nil)) }}
			gw := setupWith(t, module, member("u"), member("v"))
			gw.Discord.Errs = map[string]error{"GuildMemberRoleAdd": restError(status)}
			gw.Send(update("1", "u", streaming))
			gw.Send(update("1", "u", streaming))
			gw.Advance(10*time.Minute - time.Second)
			gw.Send(update("1", "u", streaming))
			wantCalls(t, gw, "GuildMemberRoleAdd 1 u live")

			gw.Advance(time.Second)
			gw.Send(update("1", "u", streaming))
			gw.Send(update("1", "u", streaming))
			wantCalls(t, gw, "GuildMemberRoleAdd 1 u live", "GuildMemberRoleAdd 1 u live")
			if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
				t.Fatalf("errors logged %d:\n%s", n, logs.String())
			}

			// The cooldown is the member's own.
			gw.Discord.Reset()
			gw.Send(update("1", "v", streaming))
			wantCalls(t, gw, "GuildMemberRoleAdd 1 v live")
		})
	}
}

func TestRejoiningEndsTheCooldown(t *testing.T) {
	gw := setup(t, member("u"))
	gw.Discord.Errs = map[string]error{"GuildMemberRoleAdd": restError(http.StatusNotFound)}
	gw.Send(update("1", "u", streaming))
	gw.Discord.Errs = nil
	gw.Discord.Reset()
	left := member("u")
	left.GuildID = "1"
	gw.Send(&discordgo.GuildMemberRemove{Member: left})
	again := member("u")
	again.GuildID = "1"
	gw.Send(&discordgo.GuildMemberAdd{Member: again})

	wantCalls(t, gw, "GuildMemberRoleAdd 1 u live")
}

// The module strips the role from everyone not streaming, so it refuses a role
// whose removal would take anything else away.
func TestARoleItMustNotStripIsLeftAlone(t *testing.T) {
	for name, role := range map[string]*discordgo.Role{
		"permissions": {ID: "live", Permissions: discordgo.PermissionManageMessages},
		"managed":     {ID: "live", Managed: true},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			module := rewired{live.New(), func(d *bot.Deps) { d.Log = slog.New(slog.NewTextHandler(&logs, nil)) }}
			gw := bottest.NewGatewayWith(t, bottest.Options{
				Cfg:        config.App{WhitelistedGuilds: []string{"1"}},
				GuildsJSON: guilds,
			}, module)
			e := guildCreate("1", []*discordgo.Member{member("holder", "live"), member("streamer")},
				presence("streamer", streaming))
			e.Roles = []*discordgo.Role{role}
			gw.Send(e)
			gw.Send(update("1", "streamer", streaming))
			gw.Send(update("1", "holder"))

			wantCalls(t, gw)
			if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
				t.Fatalf("errors logged %d:\n%s", n, logs.String())
			}
		})
	}
}

func TestAPlainRoleIsManaged(t *testing.T) {
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"1"}},
		GuildsJSON: guilds,
	}, live.New())
	e := guildCreate("1", []*discordgo.Member{member("holder", "live")})
	e.Roles = []*discordgo.Role{{ID: "live"}}
	gw.Send(e)

	wantCalls(t, gw, "GuildMemberRoleRemove 1 holder live")
}

func TestEveryoneIsNeverTheLiveRole(t *testing.T) {
	var logs bytes.Buffer
	module := rewired{live.New(), func(d *bot.Deps) { d.Log = slog.New(slog.NewTextHandler(&logs, nil)) }}
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"1"}},
		GuildsJSON: `{"guilds":{"1":{"live":{"role_id":"1"}}}}`,
	}, module)
	gw.Send(guildCreate("1", []*discordgo.Member{member("holder", "1")}))
	gw.Send(update("1", "holder", streaming))

	wantCalls(t, gw)
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
		t.Fatalf("errors logged %d:\n%s", n, logs.String())
	}
}

func TestARoleEditedToBeUnsafeStopsTheModuleUntilFixed(t *testing.T) {
	gw := bottest.NewGatewayWith(t, bottest.Options{
		Cfg:        config.App{WhitelistedGuilds: []string{"1"}},
		GuildsJSON: guilds,
	}, live.New())
	e := guildCreate("1", []*discordgo.Member{member("holder", "live"), member("streamer")})
	e.Roles = []*discordgo.Role{{ID: "live"}}
	gw.Send(e)
	wantCalls(t, gw, "GuildMemberRoleRemove 1 holder live")
	gw.Discord.Reset()

	gw.Send(&discordgo.GuildRoleUpdate{GuildRole: &discordgo.GuildRole{GuildID: "1",
		Role: &discordgo.Role{ID: "live", Permissions: discordgo.PermissionManageMessages}}})
	gw.Send(update("1", "streamer", streaming))
	wantCalls(t, gw)

	gw.Send(&discordgo.GuildRoleUpdate{GuildRole: &discordgo.GuildRole{GuildID: "1", Role: &discordgo.Role{ID: "live"}}})
	wantCalls(t, gw, "GuildMemberRoleAdd 1 streamer live")
}
