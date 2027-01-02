package audit

import (
	"context"
	"sync"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

// roleCache remembers roles as they were: discordgo overwrites or removes its
// cached role before handlers run, and role events carry no old value.
type roleCache struct {
	mu   sync.Mutex
	byID map[[2]string]discordgo.Role
	// gone keeps a deleted role long enough to recognise a bot's managed
	// role after Discord has already removed it from the guild.
	gone map[[2]string]discordgo.Role
}

// put stores r. Callers hold mu.
func (c *roleCache) put(guildID string, r discordgo.Role) {
	if c.byID == nil {
		c.byID = map[[2]string]discordgo.Role{}
	}
	c.byID[[2]string{guildID, r.ID}] = r
}

func (c *roleCache) set(guildID string, r discordgo.Role) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(guildID, r)
}

// add stores r unless the role is already known, which means a later update of
// it was handled first.
func (c *roleCache) add(guildID string, r discordgo.Role) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byID[[2]string{guildID, r.ID}]; !ok {
		c.put(guildID, r)
	}
}

func (c *roleCache) get(guildID, roleID string) (discordgo.Role, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.byID[[2]string{guildID, roleID}]
	return r, ok
}

func (c *roleCache) take(guildID, roleID string) (discordgo.Role, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := [2]string{guildID, roleID}
	r, ok := c.byID[key]
	delete(c.byID, key)
	if ok {
		if c.gone == nil {
			c.gone = map[[2]string]discordgo.Role{}
		}
		c.gone[key] = r
	}
	return r, ok
}

func (c *roleCache) deleted(guildID, roleID string) (discordgo.Role, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.gone[[2]string{guildID, roleID}]
	return r, ok
}

func (m *module) registerRoles(r *bot.Router) {
	bot.On(r, func(_ context.Context, e *discordgo.GuildCreate) {
		if m.guilds[e.ID] == nil {
			return
		}
		// Copied first: refresh takes the state lock while holding the cache's.
		m.d.State.RLock()
		roles := make([]discordgo.Role, len(e.Roles))
		for i, role := range e.Roles {
			roles[i] = *role
		}
		m.d.State.RUnlock()
		for _, role := range roles {
			m.roles.set(e.ID, role)
		}
	})
	bot.On(r, m.roleCreate)
	bot.On(r, m.roleUpdate)
	bot.On(r, m.roleDelete)
}

func (m *module) roleCreate(_ context.Context, e *discordgo.GuildRoleCreate) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	m.roles.add(e.GuildID, *e.Role)
	embed := m.serverEmbed(e.GuildID, "Role Created: "+e.Role.Name, e.Role.ID, colorGreen, "")
	m.awaitRole(e.GuildID, e.Role.ID, discordgo.AuditLogActionRoleCreate, embed)
}

// refreshRole moves the cached role forward and returns it before and after.
// Handlers of two quick edits can run in either order and role events carry no
// version, so "after" is read from discordgo's cache, which is written in
// arrival order: a diff then never runs backwards. The limit is that edits
// handled late are reported as one change, or not at all if they cancel out.
func (m *module) refreshRole(guildID string, event discordgo.Role) (old, now discordgo.Role, ok bool) {
	m.roles.mu.Lock()
	defer m.roles.mu.Unlock()
	old, ok = m.roles.byID[[2]string{guildID, event.ID}]
	now = event
	latest, err := m.d.State.Role(guildID, event.ID)
	if err == nil {
		m.d.State.RLock()
		now = *latest
		m.d.State.RUnlock()
	}
	// A role missing from both was deleted and must not be cached again.
	if ok || err == nil {
		m.roles.put(guildID, now)
	}
	return old, now, ok
}

func (m *module) roleUpdate(_ context.Context, e *discordgo.GuildRoleUpdate) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	old, now, ok := m.refreshRole(e.GuildID, *e.Role)
	if !ok || (old.Name == now.Name && old.Color == now.Color && old.Permissions == now.Permissions) {
		return
	}
	embed := m.serverEmbed(e.GuildID, "Role Updated: "+now.Name, now.ID, colorOrange, "")
	if old.Name != now.Name {
		addField(embed, "Name", old.Name+" → "+now.Name)
	}
	if old.Color != now.Color {
		addField(embed, "Colour", colour(old.Color)+" → "+colour(now.Color))
	}
	if added := now.Permissions &^ old.Permissions; added != 0 {
		addField(embed, "Permissions added", permissions(added))
	}
	if removed := old.Permissions &^ now.Permissions; removed != 0 {
		addField(embed, "Permissions removed", permissions(removed))
	}
	m.awaitRole(e.GuildID, now.ID, discordgo.AuditLogActionRoleUpdate, embed)
}

func (m *module) roleDelete(_ context.Context, e *discordgo.GuildRoleDelete) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	name := "unknown role"
	if old, ok := m.roles.take(e.GuildID, e.RoleID); ok {
		name = old.Name
	}
	embed := m.serverEmbed(e.GuildID, "Role Deleted: "+name, e.RoleID, colorRed, "")
	m.awaitRole(e.GuildID, e.RoleID, discordgo.AuditLogActionRoleDelete, embed)
}

func (m *module) awaitRole(guildID, roleID string, action discordgo.AuditLogAction, embed *discordgo.MessageEmbed) {
	m.audits.await(auditKey{guildID, action, roleID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			if entry != nil && entry.UserID != "" {
				embed.Description = "by " + mention(entry.UserID)
			}
			addReason(embed, entry)
			m.send(guildID, m.everyLog(guildID), embed)
		},
	})
}

// roleName prefers the caches, then the name the audit entry carries.
func (m *module) roleName(guildID, roleID string, entry *discordgo.AuditLogEntry) string {
	if r, ok := m.roles.get(guildID, roleID); ok {
		return r.Name
	}
	if r, err := m.d.State.Role(guildID, roleID); err == nil {
		return r.Name
	}
	for _, r := range entryRoles(entry) {
		if r.id == roleID && r.name != "" {
			return r.name
		}
	}
	return "<@&" + roleID + ">"
}
