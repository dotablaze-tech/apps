package audit

import (
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	colorGreen  = 0x43b581
	colorRed    = 0xff470f
	colorOrange = 0xfaa61a
)

// Discord's embed limits, in characters.
const (
	maxTitle       = 256
	maxDescription = 4096
	maxField       = 1024
)

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-1]) + "…"
}

func (m *module) embed(color int, id, description string) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{
		Description: truncate(description, maxDescription),
		Color:       color,
		Footer:      &discordgo.MessageEmbedFooter{Text: "ID: " + id},
		Timestamp:   m.d.Now().UTC().Format(time.RFC3339),
	}
}

func addField(e *discordgo.MessageEmbed, name, value string) {
	e.Fields = append(e.Fields, &discordgo.MessageEmbedField{Name: name, Value: truncate(value, maxField)})
}

func orElse(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func mention(userID string) string { return "<@" + userID + ">" }

func channelMention(channelID string) string { return "<#" + channelID + ">" }

// by names the executor from an audit entry, or nothing without one.
func by(entry *discordgo.AuditLogEntry) string {
	if entry == nil || entry.UserID == "" {
		return ""
	}
	return " by " + mention(entry.UserID)
}

func addReason(e *discordgo.MessageEmbed, entry *discordgo.AuditLogEntry) {
	if entry != nil && entry.Reason != "" {
		addField(e, "Reason", entry.Reason)
	}
}

func author(name, iconURL string) *discordgo.MessageEmbedAuthor {
	return &discordgo.MessageEmbedAuthor{Name: truncate(name, maxTitle), IconURL: iconURL}
}

// userEmbed is headed by heading beside the user's avatar.
func (m *module) userEmbed(heading string, u discordgo.User, color int, description string) *discordgo.MessageEmbed {
	e := m.embed(color, u.ID, description)
	e.Author = author(heading, u.AvatarURL("128"))
	return e
}

// memberEmbed is userEmbed with the large avatar, used when a member comes or goes.
func (m *module) memberEmbed(heading string, u discordgo.User, color int, description string) *discordgo.MessageEmbed {
	e := m.userEmbed(heading, u, color, description)
	e.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: u.AvatarURL("256")}
	return e
}

func who(u discordgo.User) string { return mention(u.ID) + " " + u.String() }

// serverEmbed is headed by the server, for events about the server itself.
func (m *module) serverEmbed(guildID, title, id string, color int, description string) *discordgo.MessageEmbed {
	e := m.embed(color, id, description)
	e.Title = truncate(title, maxTitle)
	name, icon := "Server", ""
	if g, err := m.d.State.Guild(guildID); err == nil {
		m.d.State.RLock()
		name, icon = orElse(g.Name, name), g.IconURL("128")
		m.d.State.RUnlock()
	}
	e.Author = author(name, icon)
	return e
}

func colour(c int) string {
	if c == 0 {
		return "none"
	}
	return fmt.Sprintf("#%06x", c)
}

var permissionNames = map[int]string{
	0: "Create Invite", 1: "Kick Members", 2: "Ban Members", 3: "Administrator", 4: "Manage Channels",
	5: "Manage Server", 6: "Add Reactions", 7: "View Audit Log", 8: "Priority Speaker", 9: "Video",
	10: "View Channels", 11: "Send Messages", 12: "Send TTS Messages", 13: "Manage Messages", 14: "Embed Links",
	15: "Attach Files", 16: "Read Message History", 17: "Mention Everyone", 18: "Use External Emojis",
	19: "View Server Insights", 20: "Connect", 21: "Speak", 22: "Mute Members", 23: "Deafen Members",
	24: "Move Members", 25: "Use Voice Activity", 26: "Change Nickname", 27: "Manage Nicknames",
	28: "Manage Roles", 29: "Manage Webhooks", 30: "Manage Expressions", 31: "Use Application Commands",
	32: "Request to Speak", 33: "Manage Events", 34: "Manage Threads", 35: "Create Public Threads",
	36: "Create Private Threads", 37: "Use External Stickers", 38: "Send Messages in Threads",
	39: "Use Activities", 40: "Timeout Members", 41: "View Monetization Analytics", 42: "Use Soundboard",
	43: "Create Expressions", 44: "Create Events", 45: "Use External Sounds", 46: "Send Voice Messages",
	49: "Send Polls", 50: "Use External Apps",
}

func permissions(bits int64) string {
	var names []string
	for i := range 63 {
		if bits&(1<<i) == 0 {
			continue
		}
		name, ok := permissionNames[i]
		if !ok {
			name = fmt.Sprintf("Permission bit %d", i)
		}
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}
