package audit

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

func (m *module) registerMembers(r *bot.Router) {
	bot.On(r, m.memberAdd)
	bot.On(r, m.memberRemove)
	bot.On(r, m.memberUpdate)
	bot.On(r, func(_ context.Context, e *discordgo.GuildBanAdd) {
		m.ban(e.GuildID, e.User, discordgo.AuditLogActionMemberBanAdd, "Member Banned", "was banned", colorRed)
	})
	bot.On(r, func(_ context.Context, e *discordgo.GuildBanRemove) {
		m.ban(e.GuildID, e.User, discordgo.AuditLogActionMemberBanRemove, "Member Unbanned", "was unbanned", colorGreen)
	})
}

// userOf copies an event's user: discordgo's cache shares the pointer and
// writes to it from later events.
func (m *module) userOf(u *discordgo.User) discordgo.User {
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	return *u
}

func (m *module) memberAdd(_ context.Context, e *discordgo.GuildMemberAdd) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	u := m.userOf(e.User)
	description := who(u)
	if created, err := discordgo.SnowflakeTimestamp(u.ID); err == nil {
		// Discord renders this as an age in the reader's own language.
		description += fmt.Sprintf("\nAccount created <t:%d:R>", created.Unix())
	}
	m.send(e.GuildID, m.everyLog(e.GuildID), m.memberEmbed("Member Joined", u, colorGreen, description))
}

// A kick and a voluntary leave are the same event; only the audit log differs.
func (m *module) memberRemove(_ context.Context, e *discordgo.GuildMemberRemove) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	guildID, u := e.GuildID, m.userOf(e.User)
	embed := m.memberEmbed("Member Left", u, colorRed, who(u))
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberKick, u.ID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			if entry != nil {
				embed.Author.Name = "Member Kicked"
				embed.Description += " was kicked" + by(entry)
				addReason(embed, entry)
			}
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}

func (m *module) ban(guildID string, user *discordgo.User, action discordgo.AuditLogAction, heading, verb string, color int) {
	if m.guilds[guildID] == nil {
		return
	}
	u := m.userOf(user)
	embed := m.memberEmbed(heading, u, color, who(u)+" "+verb)
	m.audits.await(auditKey{guildID, action, u.ID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			embed.Description += by(entry)
			addReason(embed, entry)
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}

type memberState struct {
	user  discordgo.User
	nick  string
	roles []string
}

func (m *module) snapshot(member *discordgo.Member) memberState {
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	return memberState{user: *member.User, nick: member.Nick, roles: slices.Clone(member.Roles)}
}

func (m *module) memberUpdate(_ context.Context, e *discordgo.GuildMemberUpdate) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	// The cache already holds the new member, so BeforeUpdate is the only old
	// value. Without a join date it is a placeholder made from a presence,
	// with no roles or nickname to compare.
	if e.BeforeUpdate == nil || e.BeforeUpdate.JoinedAt.IsZero() {
		m.d.Log.Debug("member update with no previous state", "guild", e.GuildID)
		return
	}
	before, after := m.snapshot(e.BeforeUpdate), m.snapshot(e.Member)
	added := missing(after.roles, before.roles)
	removed := missing(before.roles, after.roles)
	if len(added)+len(removed) > 0 {
		m.awaitRoles(e.GuildID, after.user, added, removed)
	}
	if before.nick != after.nick {
		m.awaitNick(e.GuildID, after.user, before.nick, after.nick)
	}
}

// missing returns the members of a that b lacks.
func missing(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(id string) bool { return slices.Contains(b, id) })
}

type roleRef struct {
	id, name string
	added    bool
}

// entryRoles lists the roles a MEMBER_ROLE_UPDATE entry added or removed.
func entryRoles(entry *discordgo.AuditLogEntry) []roleRef {
	if entry == nil {
		return nil
	}
	var out []roleRef
	for _, c := range entry.Changes {
		if c.Key == nil || (*c.Key != discordgo.AuditLogChangeKeyRoleAdd && *c.Key != discordgo.AuditLogChangeKeyRoleRemove) {
			continue
		}
		list, _ := c.NewValue.([]any)
		for _, item := range list {
			role, _ := item.(map[string]any)
			id, _ := role["id"].(string)
			name, _ := role["name"].(string)
			if id != "" {
				out = append(out, roleRef{id: id, name: name, added: *c.Key == discordgo.AuditLogChangeKeyRoleAdd})
			}
		}
	}
	return out
}

// covers reports whether the entry records this role being added, or removed.
func covers(entry *discordgo.AuditLogEntry, roleID string, added bool) bool {
	return slices.ContainsFunc(entryRoles(entry), func(r roleRef) bool { return r.id == roleID && r.added == added })
}

func (m *module) awaitRoles(guildID string, u discordgo.User, added, removed []string) {
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberRoleUpdate, u.ID}, &waiter{
		accepts: func(entry *discordgo.AuditLogEntry) bool {
			return slices.ContainsFunc(added, func(id string) bool { return covers(entry, id, true) }) ||
				slices.ContainsFunc(removed, func(id string) bool { return covers(entry, id, false) })
		},
		done: func(entry *discordgo.AuditLogEntry) {
			var lines []string
			line := func(verb, id string, isAdd bool) {
				executor := ""
				if covers(entry, id, isAdd) {
					executor = by(entry)
				}
				lines = append(lines, fmt.Sprintf("%s %s the %s role%s",
					mention(u.ID), verb, m.roleName(guildID, id, entry), executor))
			}
			for _, id := range added {
				line("was given", id, true)
			}
			for _, id := range removed {
				line("was removed from", id, false)
			}
			color := colorOrange
			switch {
			case len(removed) == 0:
				color = colorGreen
			case len(added) == 0:
				color = colorRed
			}
			m.send(guildID, m.everyLog(guildID), m.userEmbed(u.String(), u, color, strings.Join(lines, "\n")))
		},
	})
}

// entryNick returns the new nickname of a MEMBER_UPDATE entry. The same action
// also covers timeouts, mutes and deafens.
func entryNick(entry *discordgo.AuditLogEntry) (after string, ok bool) {
	for _, c := range entry.Changes {
		if c.Key != nil && *c.Key == discordgo.AuditLogChangeKeyNick {
			after, _ = c.NewValue.(string)
			return after, true
		}
	}
	return "", false
}

func (m *module) awaitNick(guildID string, u discordgo.User, before, after string) {
	embed := m.userEmbed(u.String(), u, colorOrange, mention(u.ID)+" nickname changed")
	addField(embed, "Before", orElse(before, "None"))
	addField(embed, "After", orElse(after, "None"))
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberUpdate, u.ID}, &waiter{
		accepts: func(entry *discordgo.AuditLogEntry) bool {
			to, ok := entryNick(entry)
			return ok && to == after
		},
		done: func(entry *discordgo.AuditLogEntry) {
			embed.Description += by(entry)
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}
