package audit

import (
	"testing"

	"github.com/bwmarrin/discordgo"
)

func role(r discordgo.Role) *discordgo.GuildRole {
	return &discordgo.GuildRole{GuildID: guildID, Role: &r}
}

func TestRoleCreated(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildRoleCreate{GuildRole: role(discordgo.Role{ID: "800", Name: "Spark"})})
	h.gw.Send(entry(discordgo.AuditLogActionRoleCreate, modID, "800"))
	e := h.post()
	h.check(e, "Blazes / Role Created: Spark", "by <@"+modID+">", colorGreen, "800")
	if e.Author.IconURL == "" {
		t.Fatal("role embeds carry the guild icon")
	}
}

func TestRoleDeletedNamesTheRoleFromTheCache(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildRoleDelete{GuildID: guildID, RoleID: liveRole})
	h.none()
	h.timers.expire()
	h.check(h.post(), "Blazes / Role Deleted: Live", "", colorRed, liveRole)
}

func TestRoleUpdateShowsNameColourAndPermissions(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{
		ID: modRole, Name: "Staff", Color: 0x00ff00, Permissions: discordgo.PermissionBanMembers,
	})})
	h.gw.Send(entry(discordgo.AuditLogActionRoleUpdate, modID, modRole))
	e := h.post()
	h.check(e, "Blazes / Role Updated: Staff", "by <@"+modID+">", colorOrange, modRole)
	for name, want := range map[string]string{
		"Name":                "Mod → Staff",
		"Colour":              "none → #00ff00",
		"Permissions added":   "Ban Members",
		"Permissions removed": "Kick Members",
	} {
		if got := field(e, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// Reordering roles sends an update for each one that moved.
func TestRolePositionChangeIsNotLogged(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{
		ID: modRole, Name: "Mod", Permissions: discordgo.PermissionKickMembers, Position: 4,
	})})
	h.timers.expire()
	h.none()
}

func TestRoleUpdateComparesAgainstThePreviousUpdate(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{ID: liveRole, Name: "On Air", Color: 0xff0000})})
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{ID: liveRole, Name: "Streaming", Color: 0xff0000})})
	h.timers.expire()
	got := h.posts()
	if len(got) != 2 || field(got[1], "Name") != "On Air → Streaming" {
		t.Fatalf("got %s", dump(got))
	}
}

// discordgo caches each update in arrival order, then handles them in any order.
func (h *harness) handledBackwards(first, second any) {
	h.t.Helper()
	for _, e := range []any{first, second} {
		if err := h.gw.Deps.State.OnInterface(&discordgo.Session{StateEnabled: true}, e); err != nil {
			h.t.Fatal(err)
		}
	}
	h.gw.Router.Dispatch(h.t.Context(), second)
	h.gw.Router.Dispatch(h.t.Context(), first)
}

func TestRoleUpdatesHandledOutOfOrderNeverRunBackwards(t *testing.T) {
	h := newHarness(t)
	update := func(name string) *discordgo.GuildRoleUpdate {
		return &discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{ID: liveRole, Name: name, Color: 0xff0000})}
	}
	h.handledBackwards(update("On Air"), update("Streaming"))
	h.timers.expire()
	e := h.post()
	if got := field(e, "Name"); got != "Live → Streaming" {
		t.Fatalf("Name = %q", got)
	}
}

func TestRoleCreateHandledAfterItsUpdateKeepsTheNewerRole(t *testing.T) {
	h := newHarness(t)
	h.handledBackwards(
		&discordgo.GuildRoleCreate{GuildRole: role(discordgo.Role{ID: "800", Name: "new role"})},
		&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{ID: "800", Name: "Spark"})},
	)
	h.timers.expire()
	h.posts()
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: role(discordgo.Role{ID: "800", Name: "Ember"})})
	h.timers.expire()
	if got := field(h.post(), "Name"); got != "Spark → Ember" {
		t.Fatalf("Name = %q", got)
	}
}
