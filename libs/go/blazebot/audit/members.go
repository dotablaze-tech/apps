package audit

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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

// banPair is how close a ban and a remove must be to count as one action.
// A leave or kick seconds earlier is a different event and is still logged.
const banPair = time.Second

// A kick and a voluntary leave are the same event; only the audit log differs.
// A ban also removes the member, and that leave must not be posted beside it.
func (m *module) memberRemove(_ context.Context, e *discordgo.GuildMemberRemove) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	guildID, u := e.GuildID, m.userOf(e.User)
	if m.pairedBan(guildID, u.ID) {
		return
	}
	embed := m.memberEmbed("Member Left", u, colorRed, who(u))
	m.noteRemove(guildID, u.ID)
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberKick, u.ID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			if entry != nil {
				m.dropRemove(guildID, u.ID)
				embed.Author.Name = "Member Kicked"
				embed.Description += " was kicked" + by(entry)
				addReason(embed, entry)
				m.send(guildID, m.everyLog(guildID), embed)
				return
			}
			if m.takeDroppedRemove(guildID, u.ID) {
				return
			}
			m.dropRemove(guildID, u.ID)
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}

func (m *module) ban(guildID string, user *discordgo.User, action discordgo.AuditLogAction, heading, verb string, color int) {
	if m.guilds[guildID] == nil {
		return
	}
	u := m.userOf(user)
	if action == discordgo.AuditLogActionMemberBanAdd {
		m.markBanned(guildID, u.ID)
	}
	embed := m.memberEmbed(heading, u, color, who(u)+" "+verb)
	m.audits.await(auditKey{guildID, action, u.ID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			embed.Description += by(entry)
			addReason(embed, entry)
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}

type banKey struct{ guildID, userID string }

type pendingRemove struct {
	at   time.Time
	drop bool
}

// recentBans pairs a ban with the remove that belongs to it. Events further
// apart are logged separately: a doubled entry is better than a lost one.
type recentBans struct {
	mu      sync.Mutex
	banned  map[banKey]time.Time
	removed map[banKey]pendingRemove
}

func (m *module) markBanned(guildID, userID string) {
	key := banKey{guildID, userID}
	now := m.d.Now()
	m.bans.mu.Lock()
	if m.bans.banned == nil {
		m.bans.banned = map[banKey]time.Time{}
	}
	if m.bans.removed == nil {
		m.bans.removed = map[banKey]pendingRemove{}
	}
	m.bans.banned[key] = now
	if p, ok := m.bans.removed[key]; ok && now.Sub(p.at) <= banPair {
		p.drop = true
		m.bans.removed[key] = p
	}
	m.bans.mu.Unlock()
	m.after(window, func() {
		m.bans.mu.Lock()
		if t, ok := m.bans.banned[key]; ok && t.Equal(now) {
			delete(m.bans.banned, key)
		}
		m.bans.mu.Unlock()
	})
}

func (m *module) pairedBan(guildID, userID string) bool {
	m.bans.mu.Lock()
	defer m.bans.mu.Unlock()
	at, ok := m.bans.banned[banKey{guildID, userID}]
	return ok && m.d.Now().Sub(at) <= banPair
}

func (m *module) noteRemove(guildID, userID string) {
	m.bans.mu.Lock()
	defer m.bans.mu.Unlock()
	if m.bans.removed == nil {
		m.bans.removed = map[banKey]pendingRemove{}
	}
	m.bans.removed[banKey{guildID, userID}] = pendingRemove{at: m.d.Now()}
}

func (m *module) dropRemove(guildID, userID string) {
	m.bans.mu.Lock()
	defer m.bans.mu.Unlock()
	delete(m.bans.removed, banKey{guildID, userID})
}

func (m *module) takeDroppedRemove(guildID, userID string) bool {
	m.bans.mu.Lock()
	defer m.bans.mu.Unlock()
	key := banKey{guildID, userID}
	p, ok := m.bans.removed[key]
	if !ok || !p.drop {
		return false
	}
	delete(m.bans.removed, key)
	return true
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
	if after.user.Bot {
		// Discord deletes a bot's managed role before the kick or ban; that
		// removal is not a moderator taking a role away.
		removed = slices.DeleteFunc(removed, func(id string) bool {
			return m.managedRole(e.GuildID, id)
		})
	}
	if len(added)+len(removed) > 0 {
		m.awaitRoles(e.GuildID, after.user, added, removed)
	}
	if before.nick != after.nick {
		m.awaitNick(e.GuildID, after.user, before.nick, after.nick)
	}
}

func (m *module) managedRole(guildID, roleID string) bool {
	if r, ok := m.roles.get(guildID, roleID); ok {
		return r.Managed
	}
	if r, ok := m.roles.deleted(guildID, roleID); ok {
		return r.Managed
	}
	r, err := m.d.State.Role(guildID, roleID)
	return err == nil && r.Managed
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
