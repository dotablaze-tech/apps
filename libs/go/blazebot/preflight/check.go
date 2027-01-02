package preflight

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// missing compares the guild's needs with what the bot holds there.
func (m *module) missing(guildID string) ([]string, error) {
	state := m.d.State
	state.RLock()
	self := state.User
	state.RUnlock()
	if self == nil {
		return nil, errors.New("the bot's own user is not cached")
	}
	guild, err := state.Guild(guildID)
	if err != nil {
		return nil, err
	}
	member, err := state.Member(guildID, self.ID)
	if err != nil {
		return nil, err
	}

	state.RLock()
	owner := guild.OwnerID == self.ID
	roles := map[string]discordgo.Role{}
	for _, r := range guild.Roles {
		roles[r.ID] = *r
	}
	held := slices.Clone(member.Roles)
	state.RUnlock()

	everyone := roles[guildID]
	top, server := everyone, everyone.Permissions
	for _, id := range held {
		if r, ok := roles[id]; ok {
			server |= r.Permissions
			if above(r, top) {
				top = r
			}
		}
	}
	admin := owner || server&discordgo.PermissionAdministrator != 0

	var out, roleUsers []string
	add := func(line string) {
		if !slices.Contains(out, line) {
			out = append(out, line)
		}
	}
	for _, n := range m.needs[guildID] {
		switch {
		case n.channelID != "":
			name, perms, thread, err := m.channel(guildID, n.channelID, self.ID)
			if err != nil {
				add(n.feature + ": channel " + n.channelID + " is not in this server")
				continue
			}
			if n.roleID != "" {
				r, ok := roles[n.roleID]
				switch {
				case !ok:
					add(n.feature + ": ping role " + n.roleID + " does not exist")
				case !r.Mentionable && perms&discordgo.PermissionMentionEveryone == 0:
					add(n.feature + ": " + name + ": cannot ping @" + r.Name +
						" (make it mentionable or grant Mention Everyone)")
				}
				continue
			}
			want := n.perms
			if thread {
				want = want&^send | discordgo.PermissionSendMessagesInThreads
			}
			var lacks []string
			for _, p := range permissionNames {
				if want&p.bit != 0 && perms&p.bit == 0 {
					lacks = append(lacks, p.name)
				}
			}
			if len(lacks) > 0 {
				add(n.feature + ": " + name + ": " + strings.Join(lacks, ", "))
			}
		case n.roleID != "":
			if !slices.Contains(roleUsers, n.feature) {
				roleUsers = append(roleUsers, n.feature)
			}
			r, ok := roles[n.roleID]
			switch {
			case !ok:
				add(n.feature + ": role " + n.roleID + " does not exist")
			case r.Managed:
				add(n.feature + ": @" + r.Name + " is managed by an integration and cannot be given")
			case !owner && !above(top, r):
				add(n.feature + ": @" + r.Name + " is not below the bot's highest role")
			}
		case !admin && server&n.perms == 0:
			add(n.feature + ": View Audit Log")
		}
	}
	if len(roleUsers) > 0 && !admin && server&discordgo.PermissionManageRoles == 0 {
		add(strings.Join(roleUsers, ", ") + ": Manage Roles")
	}
	return out, nil
}

// channel returns the bot's permissions in a channel of the guild. A thread
// has the permissions of its parent.
func (m *module) channel(guildID, channelID, selfID string) (name string, perms int64, thread bool, err error) {
	c, err := m.d.State.Channel(channelID)
	if err != nil {
		return "", 0, false, err
	}
	m.d.State.RLock()
	owner, name, parent := c.GuildID, "#"+c.Name, c.ParentID
	thread = c.IsThread()
	m.d.State.RUnlock()
	if thread {
		// discordgo leaves a thread's guild unset; its parent's is filled in.
		_, perms, _, err = m.channel(guildID, parent, selfID)
		return name, perms, true, err
	}
	if owner != guildID {
		return "", 0, false, errors.New("channel of another guild")
	}
	perms, err = m.d.State.UserChannelPermissions(selfID, channelID)
	return name, perms, thread, err
}

// above reports whether a ranks over b; of two at one position, the older
// role, with the smaller id, ranks higher.
func above(a, b discordgo.Role) bool {
	if a.Position != b.Position {
		return a.Position > b.Position
	}
	return cmp.Or(cmp.Compare(len(a.ID), len(b.ID)), strings.Compare(a.ID, b.ID)) < 0
}
