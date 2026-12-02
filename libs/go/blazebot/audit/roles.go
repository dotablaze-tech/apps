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
}

// swap stores r and returns what was there before.
func (c *roleCache) swap(guildID string, r discordgo.Role) (old discordgo.Role, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byID == nil {
		c.byID = map[[2]string]discordgo.Role{}
	}
	key := [2]string{guildID, r.ID}
	old, ok = c.byID[key]
	c.byID[key] = r
	return old, ok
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
	return r, ok
}

func (m *module) registerRoles(r *bot.Router) {
	bot.On(r, func(_ context.Context, e *discordgo.GuildCreate) {
		if m.guilds[e.ID] == nil {
			return
		}
		m.d.State.RLock()
		defer m.d.State.RUnlock()
		for _, role := range e.Roles {
			m.roles.swap(e.ID, *role)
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
	m.roles.swap(e.GuildID, *e.Role)
	embed := m.serverEmbed(e.GuildID, "Role Created: "+e.Role.Name, e.Role.ID, colorGreen, "")
	m.awaitRole(e.GuildID, e.Role.ID, discordgo.AuditLogActionRoleCreate, embed)
}

func (m *module) roleUpdate(_ context.Context, e *discordgo.GuildRoleUpdate) {
	if m.guilds[e.GuildID] == nil {
		return
	}
	now := *e.Role
	old, ok := m.roles.swap(e.GuildID, now)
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
			m.send(guildID, embed)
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
