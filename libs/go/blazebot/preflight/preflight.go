// Package preflight logs, once per guild, the Discord permissions and role
// positions the switched-on features lack. It only reads and never stops the
// bot.
package preflight

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/levels"
)

const (
	view   = discordgo.PermissionViewChannel
	send   = discordgo.PermissionSendMessages
	embed  = discordgo.PermissionEmbedLinks
	attach = discordgo.PermissionAttachFiles
)

var permissionNames = []struct {
	bit  int64
	name string
}{
	{view, "View Channel"},
	{send, "Send Messages"},
	{discordgo.PermissionSendMessagesInThreads, "Send Messages in Threads"},
	{embed, "Embed Links"},
	{attach, "Attach Files"},
}

// need is one thing a feature requires; which fields are set says which kind.
type need struct {
	feature string
	// channelID with perms is a channel the feature posts in.
	channelID string
	perms     int64
	// roleID alone is a role the feature gives or takes; with channelID it is
	// a role the feature pings there.
	roleID string
}

type module struct {
	d     bot.Deps
	needs map[string][]need

	mu     sync.Mutex
	logged map[string]bool
}

// New returns the permission check module.
func New() bot.Module { return &module{needs: map[string][]need{}, logged: map[string]bool{}} }

func (*module) Name() string { return "preflight" }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	m.d = d
	for _, id := range d.Guilds.IDs() {
		if !d.Cfg.GuildAllowed(id) {
			continue
		}
		if needs := needsOf(d, id); len(needs) > 0 {
			m.needs[id] = needs
		}
	}
	bot.On(r, m.guildCreate)
	return nil
}

// read decodes a section leniently: the owning module reports what is wrong
// with it.
func read[T any](d bot.Deps, guildID, name string) (v T) {
	var raw json.RawMessage
	if ok, err := d.Guilds.Section(guildID, name, &raw); ok && err == nil {
		_ = json.Unmarshal(raw, &v)
	}
	return v
}

// needsOf follows each module's own rules for being switched on.
func needsOf(d bot.Deps, guildID string) []need {
	var out []need
	post := func(feature, channelID string, perms int64) {
		if channelID != "" {
			out = append(out, need{feature: feature, channelID: channelID, perms: view | send | perms})
		}
	}
	role := func(feature, roleID string) {
		if roleID != "" && roleID != guildID {
			out = append(out, need{feature: feature, roleID: roleID})
		}
	}

	welcome := read[struct {
		ChannelID   string   `json:"channel_id"`
		AutoRoleIDs []string `json:"auto_role_ids"`
	}](d, guildID, "welcome")
	post("welcome", welcome.ChannelID, embed|attach)
	for _, id := range welcome.AutoRoleIDs {
		role("welcome", id)
	}

	lv := read[struct {
		LevelupChannelID string `json:"levelup_channel_id"`
		Shadow           bool   `json:"shadow"`
		Tiers            []struct {
			RoleID string `json:"role_id"`
			Name   string `json:"name"`
		} `json:"tiers"`
	}](d, guildID, "levels")
	if !lv.Shadow {
		var art int64
		for _, t := range lv.Tiers {
			if levels.HasEmblem(t.Name) {
				art = embed | attach
			}
			role("levels", t.RoleID)
		}
		post("levels", lv.LevelupChannelID, art)
	}

	live := read[struct {
		RoleID string `json:"role_id"`
	}](d, guildID, "live")
	role("live", live.RoleID)

	if d.Cfg.TwitchEnabled() {
		twitch := read[struct {
			Subscriptions []struct {
				ChannelID  string `json:"channel_id"`
				PingRoleID string `json:"ping_role_id"`
				Style      string `json:"style"`
			} `json:"subscriptions"`
		}](d, guildID, "twitch")
		for _, s := range twitch.Subscriptions {
			// A compact alert is a link for Discord to preview.
			if s.Style == "compact" {
				post("twitch", s.ChannelID, embed)
				continue
			}
			post("twitch", s.ChannelID, embed|attach)
			if s.ChannelID != "" && s.PingRoleID != "" {
				out = append(out, need{feature: "twitch", channelID: s.ChannelID, roleID: s.PingRoleID})
			}
		}
	}

	promo := read[struct {
		Enabled   bool   `json:"enabled"`
		ChannelID string `json:"channel_id"`
		MinLevel  int    `json:"min_level"`
	}](d, guildID, "promo")
	if promo.Enabled && promo.MinLevel >= 1 {
		post("promo", promo.ChannelID, 0)
	}

	type output struct {
		ChannelID string `json:"channel_id"`
	}
	audit := read[struct {
		ChannelID string   `json:"channel_id"`
		Outputs   []output `json:"outputs"`
	}](d, guildID, "audit")
	logs := false
	for _, o := range append(audit.Outputs, output{audit.ChannelID}) {
		post("audit", o.ChannelID, embed)
		logs = logs || o.ChannelID != ""
	}
	if logs {
		out = append(out, need{feature: "audit", perms: discordgo.PermissionViewAuditLogs})
	}
	return out
}

func (m *module) guildCreate(_ context.Context, e *discordgo.GuildCreate) {
	if e.Guild == nil || e.Unavailable || len(m.needs[e.ID]) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logged[e.ID] {
		return
	}
	missing, err := m.missing(e.ID)
	if err != nil {
		m.d.Log.Warn("cannot check Discord permissions", "guild", e.ID, "error", err)
		return
	}
	m.logged[e.ID] = true
	if len(missing) == 0 {
		m.d.Log.Info("Discord permissions are complete", "guild", e.ID)
		return
	}
	m.d.Log.Warn("missing Discord permissions", "guild", e.ID, "missing", missing)
}
