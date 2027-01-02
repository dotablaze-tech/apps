package audit

import "github.com/bwmarrin/discordgo"

// everyoneSees reports whether @everyone can view the channel; known is false
// when the cache cannot say, including for another guild's channel.
func everyoneSees(state *discordgo.State, guildID, channelID string) (sees, known bool) {
	c, err := state.Channel(channelID)
	if err != nil {
		return false, false
	}
	state.RLock()
	owner, kind, parent := c.GuildID, c.Type, c.ParentID
	thread := c.IsThread()
	var allow, deny int64
	for _, o := range c.PermissionOverwrites {
		// The @everyone role has the guild's ID.
		if o.Type == discordgo.PermissionOverwriteTypeRole && o.ID == guildID {
			allow, deny = o.Allow, o.Deny
		}
	}
	state.RUnlock()
	// discordgo leaves a thread's guild unset; its parent's is filled in.
	if thread {
		sees, known = everyoneSees(state, guildID, parent)
		return sees && kind != discordgo.ChannelTypeGuildPrivateThread, known
	}
	if owner != guildID {
		return false, false
	}

	role, err := state.Role(guildID, guildID)
	if err != nil {
		return false, false
	}
	state.RLock()
	defer state.RUnlock()
	if role.Permissions&discordgo.PermissionAdministrator != 0 {
		return true, true
	}
	return (role.Permissions&^deny|allow)&discordgo.PermissionViewChannel != 0, true
}

// usable reports whether s may be posted to. A full log carries private
// messages, so one that @everyone can view, or that cannot be checked, is
// refused. It is asked before every post, so fixing the channel is enough.
func (m *module) usable(s *sink) bool {
	if !s.all {
		return true
	}
	sees, known := everyoneSees(m.d.State, s.guildID, s.channelID)
	if known && !sees {
		if s.refused.Swap(false) {
			m.d.Log.Info("audit log with scope all is private again", "guild", s.guildID, "channel", s.channelID)
		}
		return true
	}
	if !s.refused.Swap(true) {
		reason := "@everyone can view the channel"
		if !known {
			reason = "the channel is not known in this server"
		}
		m.d.Log.Error("audit log with scope all refused; nothing is posted to it",
			"guild", s.guildID, "channel", s.channelID, "reason", reason)
	}
	return false
}
