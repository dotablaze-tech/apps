package audit

import (
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func TestJoinShowsAccountAge(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildMemberAdd{Member: &discordgo.Member{GuildID: guildID, User: user()}})
	e := h.post()
	h.check(e, "Member Joined", "<@"+userID+"> noura\nAccount created <t:1462015105:R>", colorGreen, userID)
	if e.Thumbnail == nil || e.Thumbnail.URL == "" || e.Author.IconURL == "" {
		t.Fatal("member embeds carry the avatar")
	}
}

func TestLeaveWaitsForAKickEntryThenPostsWithout(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildMemberRemove{Member: &discordgo.Member{GuildID: guildID, User: user()}})
	h.none()
	if len(h.timers.all) != 1 || h.timers.all[0].d != 5*time.Second {
		t.Fatalf("timers %+v", h.timers.all)
	}
	h.timers.expire()
	h.check(h.post(), "Member Left", "<@"+userID+"> noura", colorRed, userID)
}

func TestKickNamesTheModerator(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildMemberRemove{Member: &discordgo.Member{GuildID: guildID, User: user()}})
	kick := entry(discordgo.AuditLogActionMemberKick, modID, userID)
	kick.Reason = "spam"
	h.gw.Send(kick)
	e := h.post()
	h.check(e, "Member Kicked", "<@"+userID+"> noura was kicked by <@"+modID+">", colorRed, userID)
	if field(e, "Reason") != "spam" {
		t.Fatalf("fields %s", dump([]*discordgo.MessageEmbed{e}))
	}
	h.timers.expire()
	h.none()
}

func TestRoleDiffOneLinePerRole(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", liveRole))
	h.timers.expire()
	h.check(h.post(), "noura",
		"<@"+userID+"> was given the Live role\n<@"+userID+"> was removed from the Mod role", colorOrange, userID)
}

func TestRoleAddedOnlyIsGreenRemovedOnlyIsRed(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", modRole, liveRole))
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role", colorGreen, userID)

	h.gw.Send(memberUpdate("", modRole))
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> was removed from the Live role", colorRed, userID)
}

func TestExecutorCorrelation(t *testing.T) {
	for name, executor := range map[string]string{"human": modID, "bot": selfID} {
		for order, entryFirst := range map[string]bool{"event first": false, "entry first": true} {
			t.Run(name+" "+order, func(t *testing.T) {
				h := newHarness(t)
				audit := entry(discordgo.AuditLogActionMemberRoleUpdate, executor, userID,
					roleChange(discordgo.AuditLogChangeKeyRoleAdd, liveRole, "Live"))
				if entryFirst {
					h.gw.Send(audit)
					h.gw.Send(memberUpdate("", modRole, liveRole))
				} else {
					h.gw.Send(memberUpdate("", modRole, liveRole))
					h.none()
					h.gw.Send(audit)
				}
				h.check(h.post(), "noura", "<@"+userID+"> was given the Live role by <@"+executor+">", colorGreen, userID)
				h.timers.expire()
				h.none()
			})
		}
	}
}

func TestEntryOutsideTheWindowIsNotUsed(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, modID, userID,
		roleChange(discordgo.AuditLogChangeKeyRoleAdd, liveRole, "Live")))
	h.gw.Advance(6 * time.Second)
	h.gw.Send(memberUpdate("", modRole, liveRole))
	h.none()
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role", colorGreen, userID)
}

func TestEntryForAnotherTargetOrRoleIsNotUsed(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", modRole, liveRole))
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, modID, "other",
		roleChange(discordgo.AuditLogChangeKeyRoleAdd, liveRole, "Live")))
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, modID, userID,
		roleChange(discordgo.AuditLogChangeKeyRoleAdd, "123", "Else")))
	h.none()
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role", colorGreen, userID)
}

func TestTwoRoleChangesGetTheirOwnExecutors(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", modRole, liveRole))
	h.gw.Send(memberUpdate("", liveRole))
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, "2", userID,
		roleChange(discordgo.AuditLogChangeKeyRoleRemove, modRole, "Mod")))
	h.check(h.post(), "noura", "<@"+userID+"> was removed from the Mod role by <@2>", colorRed, userID)
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, "3", userID,
		roleChange(discordgo.AuditLogChangeKeyRoleAdd, liveRole, "Live")))
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role by <@3>", colorGreen, userID)
}

// A presence update for a member not yet received seeds the cache with no
// roles or join date; diffing against it would report every role as new.
func TestPlaceholderMemberIsNotDiffed(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.PresenceUpdate{GuildID: guildID, Presence: discordgo.Presence{
		User: &discordgo.User{ID: "55"}, Status: discordgo.StatusOnline,
	}})
	update := func() *discordgo.GuildMemberUpdate {
		return &discordgo.GuildMemberUpdate{Member: &discordgo.Member{
			GuildID: guildID, User: &discordgo.User{ID: "55", Username: "late", Discriminator: "0"},
			Roles: []string{modRole}, Nick: "L", JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		}}
	}
	h.gw.Send(update())
	h.timers.expire()
	h.none()

	// The member is known from then on.
	next := update()
	next.Roles = []string{modRole, liveRole}
	h.gw.Send(next)
	h.timers.expire()
	h.check(h.post(), "late", "<@55> was given the Live role", colorGreen, "55")
}

// The member list requested at startup is what makes offline members diffable.
func TestMemberFromAChunkIsDiffed(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildMembersChunk{GuildID: guildID, Members: []*discordgo.Member{{
		User:     &discordgo.User{ID: "55", Username: "late", Discriminator: "0"},
		JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}}})
	h.gw.Send(&discordgo.GuildMemberUpdate{Member: &discordgo.Member{
		GuildID: guildID, User: &discordgo.User{ID: "55", Username: "late", Discriminator: "0"},
		Roles: []string{liveRole}, JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}})
	h.timers.expire()
	h.check(h.post(), "late", "<@55> was given the Live role", colorGreen, "55")
}

func TestNicknameChange(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("Nu", modRole))
	h.gw.Send(entry(discordgo.AuditLogActionMemberUpdate, modID, userID,
		change(discordgo.AuditLogChangeKeyNick, nil, "Nu")))
	e := h.post()
	h.check(e, "noura", "<@"+userID+"> nickname changed by <@"+modID+">", colorOrange, userID)
	if field(e, "Before") != "None" || field(e, "After") != "Nu" {
		t.Fatalf("fields %s", dump([]*discordgo.MessageEmbed{e}))
	}
}

// A timeout is also a MEMBER_UPDATE entry and must not name a nickname change.
func TestUnrelatedMemberUpdateEntryIsIgnored(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(entry(discordgo.AuditLogActionMemberUpdate, modID, userID,
		change("communication_disabled_until", nil, "2026-01-02T00:00:00Z")))
	h.gw.Send(memberUpdate("Nu", modRole))
	h.none()
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> nickname changed", colorOrange, userID)
}

func TestUpdateWithoutRoleOrNickChangePostsNothing(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", modRole))
	h.timers.expire()
	h.none()
}

func TestBanAndUnban(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildBanAdd{GuildID: guildID, User: user()})
	h.gw.Send(entry(discordgo.AuditLogActionMemberBanAdd, modID, userID))
	h.check(h.post(), "Member Banned", "<@"+userID+"> noura was banned by <@"+modID+">", colorRed, userID)

	h.gw.Send(&discordgo.GuildBanRemove{GuildID: guildID, User: user()})
	h.timers.expire()
	h.check(h.post(), "Member Unbanned", "<@"+userID+"> noura was unbanned", colorGreen, userID)
}

func banAdd() *discordgo.GuildBanAdd {
	return &discordgo.GuildBanAdd{GuildID: guildID, User: user()}
}

func TestBanDoesNotAlsoPostALeave(t *testing.T) {
	for name, banFirst := range map[string]bool{"ban first": true, "remove first": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			if banFirst {
				h.gw.Send(banAdd())
				h.gw.Send(entry(discordgo.AuditLogActionMemberBanAdd, modID, userID))
				h.gw.Send(leave())
			} else {
				h.gw.Send(leave())
				h.gw.Send(banAdd())
				h.gw.Send(entry(discordgo.AuditLogActionMemberBanAdd, modID, userID))
			}
			h.timers.expire()
			h.check(h.post(), "Member Banned", "<@"+userID+"> noura was banned by <@"+modID+">", colorRed, userID)
		})
	}
}

func TestLeaveThenBanSecondsLaterLogsBoth(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(leave())
	h.gw.Advance(3 * time.Second)
	h.gw.Send(banAdd())
	h.gw.Send(entry(discordgo.AuditLogActionMemberBanAdd, modID, userID))
	h.timers.expire()
	got := h.posts()
	if len(got) != 2 {
		t.Fatalf("want leave and ban, got %s", dump(got))
	}
	byHeading := map[string]*discordgo.MessageEmbed{}
	for _, e := range got {
		byHeading[heading(e)] = e
	}
	if byHeading["Member Left"] == nil || byHeading["Member Banned"] == nil {
		t.Fatalf("want leave and ban, got %s", dump(got))
	}
	left, banned := byHeading["Member Left"], byHeading["Member Banned"]
	if left.Description != "<@"+userID+"> noura" || banned.Description != "<@"+userID+"> noura was banned by <@"+modID+">" {
		t.Fatalf("got %s", dump(got))
	}
}

func TestKickThenBanLogsBoth(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(leave())
	h.gw.Send(entry(discordgo.AuditLogActionMemberKick, modID, userID))
	h.check(h.post(), "Member Kicked", "<@"+userID+"> noura was kicked by <@"+modID+">", colorRed, userID)

	h.gw.Advance(3 * time.Second)
	h.gw.Send(banAdd())
	h.gw.Send(entry(discordgo.AuditLogActionMemberBanAdd, modID, userID))
	h.timers.expire()
	h.check(h.post(), "Member Banned", "<@"+userID+"> noura was banned by <@"+modID+">", colorRed, userID)
}

func TestLeaveWithoutABanEventIsLogged(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(leave())
	h.timers.expire()
	h.check(h.post(), "Member Left", "<@"+userID+"> noura", colorRed, userID)
}

func TestLeaveAndKickStayWhenTheMemberWasNotBanned(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(leave())
	h.timers.expire()
	h.check(h.post(), "Member Left", "<@"+userID+"> noura", colorRed, userID)

	h.gw.Send(leave())
	h.gw.Send(entry(discordgo.AuditLogActionMemberKick, modID, userID))
	h.check(h.post(), "Member Kicked", "<@"+userID+"> noura was kicked by <@"+modID+">", colorRed, userID)
}

// An entry for taking a role away says nothing about the same role being given.
func TestExecutorIsMatchedByAddOrRemove(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", modRole, liveRole))
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, modID, userID,
		roleChange(discordgo.AuditLogChangeKeyRoleRemove, liveRole, "Live")))
	h.none()
	h.timers.expire()
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role", colorGreen, userID)
}

const (
	botUserID = "88"
	botRole   = "702"
)

func botUser() *discordgo.User {
	return &discordgo.User{ID: botUserID, Username: "helper", Discriminator: "0", Bot: true}
}

func botMember(roles ...string) *discordgo.Member {
	return &discordgo.Member{
		GuildID: guildID, User: botUser(), Roles: roles,
		JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func (h *harness) addBot() {
	h.t.Helper()
	h.gw.Send(&discordgo.GuildRoleCreate{GuildRole: &discordgo.GuildRole{
		GuildID: guildID, Role: &discordgo.Role{ID: botRole, Name: "helper", Managed: true},
	}})
	h.gw.Send(&discordgo.GuildMemberAdd{Member: botMember(botRole)})
	h.timers.expire()
	h.posts()
}

func TestKickOrBanOfABotDoesNotLogItsManagedRoleRemoval(t *testing.T) {
	for name, roleFirst := range map[string]bool{"role deleted first": true, "member updated first": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.addBot()
			update := &discordgo.GuildMemberUpdate{Member: botMember()}
			del := &discordgo.GuildRoleDelete{GuildID: guildID, RoleID: botRole}
			if roleFirst {
				h.gw.Send(del)
				h.gw.Send(update)
			} else {
				h.gw.Send(update)
				h.gw.Send(del)
			}
			h.timers.expire()
			got := h.posts()
			if len(got) != 1 || heading(got[0]) != "Blazes / Role Deleted: helper" {
				t.Fatalf("got %s", dump(got))
			}
		})
	}
}

func TestBotLosingANormalRoleIsStillLogged(t *testing.T) {
	h := newHarness(t)
	h.addBot()
	h.gw.Send(&discordgo.GuildMemberUpdate{Member: botMember(botRole, liveRole)})
	h.timers.expire()
	h.check(h.post(), "helper", "<@"+botUserID+"> was given the Live role", colorGreen, botUserID)

	h.gw.Send(&discordgo.GuildMemberUpdate{Member: botMember(botRole)})
	h.timers.expire()
	h.check(h.post(), "helper", "<@"+botUserID+"> was removed from the Live role", colorRed, botUserID)
}

func TestExecutorIsNamedOnlyOnTheLinesItsEntryCovers(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(memberUpdate("", liveRole))
	h.gw.Send(entry(discordgo.AuditLogActionMemberRoleUpdate, modID, userID,
		roleChange(discordgo.AuditLogChangeKeyRoleAdd, liveRole, "Live")))
	h.check(h.post(), "noura", "<@"+userID+"> was given the Live role by <@"+modID+">\n<@"+userID+
		"> was removed from the Mod role", colorOrange, userID)
}
