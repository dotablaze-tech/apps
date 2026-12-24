package levels

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

const (
	pageSize = 10
	// Bounds the page option so the row offset stays small.
	maxPage = 10000
	colour  = 0xf97316
	// The cyan of the tier emblems' announcement.
	tierColour = 0x5ce1e6
)

func (m *module) commands(r *bot.Router) {
	guildOnly := []discordgo.InteractionContextType{discordgo.InteractionContextGuild}
	r.Command(&discordgo.ApplicationCommand{
		Name:        "rank",
		Description: "Show a member's level, XP and place on the leaderboard",
		Contexts:    &guildOnly,
		Options: []*discordgo.ApplicationCommandOption{{
			Type:        discordgo.ApplicationCommandOptionUser,
			Name:        "user",
			Description: "Whose rank to show; yours if left empty",
		}},
	}, m.rank)
	minPage := 1.0
	r.Command(&discordgo.ApplicationCommand{
		Name:        "leaderboard",
		Description: "Show the members with the most XP",
		Contexts:    &guildOnly,
		Options: []*discordgo.ApplicationCommandOption{{
			Type:        discordgo.ApplicationCommandOptionInteger,
			Name:        "page",
			Description: "Ten members per page",
			MinValue:    &minPage,
			MaxValue:    maxPage,
		}},
	}, m.leaderboard)
	permissions := int64(discordgo.PermissionManageGuild)
	r.Command(&discordgo.ApplicationCommand{
		Name:                     "levels",
		Description:              "Level management commands",
		Contexts:                 &guildOnly,
		DefaultMemberPermissions: &permissions,
		Options: []*discordgo.ApplicationCommandOption{{
			Type:        discordgo.ApplicationCommandOptionSubCommand,
			Name:        "stats",
			Description: "Show monthly level and tier stats",
		}},
	}, m.stats)
}

func (m *module) stats(ctx context.Context, i *discordgo.InteractionCreate) {
	if i.Member == nil || i.Member.Permissions&(discordgo.PermissionManageGuild|discordgo.PermissionAdministrator) == 0 {
		m.refuse(ctx, i, "You need Manage Server to view level stats.")
		return
	}
	cfg, ok := m.settings(i.GuildID)
	if !ok {
		m.refuse(ctx, i, "Levels are not enabled in this server.")
		return
	}
	members, err := m.opts.Store.AwardedSince(ctx, i.GuildID, m.d.Now().Add(-30*24*time.Hour))
	if err != nil {
		m.unavailable(ctx, i, err)
		return
	}
	counts := make([]int, len(cfg.Tiers))
	noTier, highest := 0, -1
	for n, t := range cfg.Tiers {
		if highest == -1 || t.Level > cfg.Tiers[highest].Level {
			highest = n
		}
	}
	for _, member := range members {
		level, _, _ := progress(member.XP)
		best, hasTier := topTier(cfg.Tiers, level)
		if !hasTier {
			noTier++
			continue
		}
		for n, t := range cfg.Tiers {
			if t.RoleID == best.RoleID && t.Level == best.Level {
				counts[n]++
				break
			}
		}
	}
	field := func(name, value string) *discordgo.MessageEmbedField {
		return &discordgo.MessageEmbedField{Name: name, Value: value, Inline: true}
	}
	fields := []*discordgo.MessageEmbedField{field("Monthly chatters", strconv.Itoa(len(members)))}
	share := func(count int) string {
		percent := 0.0
		if len(members) > 0 {
			percent = float64(count) * 100 / float64(len(members))
		}
		return fmt.Sprintf("%d (%.1f%%)", count, percent)
	}
	fields = append(fields, field("No tier", share(noTier)))
	for n, t := range cfg.Tiers {
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("Level %d", t.Level)
		}
		fields = append(fields, field(name, share(counts[n])))
	}
	highestCount := 0
	if highest >= 0 {
		highestCount = counts[highest]
	}
	fields = append(fields, field("Highest tier", strconv.Itoa(highestCount)))
	m.respond(ctx, i, &discordgo.InteractionResponseData{
		Flags:  discordgo.MessageFlagsEphemeral,
		Embeds: []*discordgo.MessageEmbed{{Title: "Level stats", Color: colour, Fields: fields}},
	})
}

func (m *module) rank(ctx context.Context, i *discordgo.InteractionCreate) {
	cfg, ok := m.settings(i.GuildID)
	if !ok || i.Member == nil || i.Member.User == nil {
		m.refuse(ctx, i, "Levels are not enabled in this server.")
		return
	}
	target := i.Member.User
	data := i.ApplicationCommandData()
	for _, o := range data.Options {
		if o.Name != "user" {
			continue
		}
		target = o.UserValue(nil)
		if data.Resolved != nil && data.Resolved.Users[target.ID] != nil {
			target = data.Resolved.Users[target.ID]
		}
	}
	if target.Bot {
		m.refuse(ctx, i, "Bots do not earn XP.")
		return
	}
	name := target.DisplayName()
	if name == "" {
		name = target.ID
	}

	member, position, found, err := m.opts.Store.Rank(ctx, i.GuildID, target.ID)
	if err != nil {
		m.unavailable(ctx, i, err)
		return
	}
	if !found {
		m.refuse(ctx, i, name+" has not earned any XP yet.")
		return
	}
	level, into, needed := progress(member.XP)
	field := func(name, value string) *discordgo.MessageEmbedField {
		return &discordgo.MessageEmbedField{Name: name, Value: value, Inline: true}
	}
	thumbnail := target.AvatarURL("128")
	var files []*discordgo.File
	if t, ok := topTier(cfg.Tiers, level); ok {
		if file, url, ok := emblem(t.Name); ok {
			thumbnail, files = url, []*discordgo.File{file}
		}
	}
	m.reply(ctx, i, cfg, &discordgo.MessageEmbed{
		Title:     name,
		Color:     colour,
		Thumbnail: &discordgo.MessageEmbedThumbnail{URL: thumbnail},
		Fields: []*discordgo.MessageEmbedField{
			field("Rank", "#"+strconv.Itoa(position)),
			field("Level", strconv.Itoa(level)),
			field("XP", grouped(into)+" / "+grouped(needed)),
			field("Total XP", grouped(member.XP)),
		},
	}, files...)
}

func (m *module) leaderboard(ctx context.Context, i *discordgo.InteractionCreate) {
	cfg, ok := m.settings(i.GuildID)
	if !ok {
		m.refuse(ctx, i, "Levels are not enabled in this server.")
		return
	}
	page := 1
	for _, o := range i.ApplicationCommandData().Options {
		if o.Name == "page" {
			page = int(max(1, min(o.IntValue(), maxPage)))
		}
	}
	offset := (page - 1) * pageSize
	members, total, err := m.opts.Store.Page(ctx, i.GuildID, offset, pageSize)
	if err != nil {
		m.unavailable(ctx, i, err)
		return
	}
	if total == 0 {
		m.refuse(ctx, i, "Nobody has earned XP yet.")
		return
	}
	pages := (total + pageSize - 1) / pageSize
	if page > pages {
		plural := "s"
		if pages == 1 {
			plural = ""
		}
		m.refuse(ctx, i, fmt.Sprintf("The leaderboard has %d page%s.", pages, plural))
		return
	}
	lines := make([]string, len(members))
	for n, member := range members {
		level, _, _ := progress(member.XP)
		lines[n] = fmt.Sprintf("**#%d** %s · Level %d · %s XP", offset+n+1, m.label(i.GuildID, member), level, grouped(member.XP))
	}
	m.reply(ctx, i, cfg, &discordgo.MessageEmbed{
		Title:       "Leaderboard",
		Color:       colour,
		Description: strings.Join(lines, "\n"),
		Footer:      &discordgo.MessageEmbedFooter{Text: fmt.Sprintf("Page %d of %d", page, pages)},
	})
}

// label mentions a member the cache knows. A mention of anyone else tends to
// render as a bare ID, so their imported username is shown instead.
func (m *module) label(guildID string, member Member) string {
	if _, err := m.d.State.Member(guildID, member.UserID); err != nil && member.Username != "" {
		return strings.ReplaceAll(member.Username, "_", `\_`)
	}
	return "<@" + member.UserID + ">"
}

// reply answers with embed, publicly only in the channels meant for it.
func (m *module) reply(ctx context.Context, i *discordgo.InteractionCreate, cfg settings, embed *discordgo.MessageEmbed, files ...*discordgo.File) {
	data := &discordgo.InteractionResponseData{Embeds: []*discordgo.MessageEmbed{embed}, Files: files}
	if i.ChannelID != cfg.LevelupChannelID && !slices.Contains(cfg.BotChannelIDs, i.ChannelID) {
		data.Flags = discordgo.MessageFlagsEphemeral
	}
	m.respond(ctx, i, data)
}

// refuse answers only the caller with a short explanation.
func (m *module) refuse(ctx context.Context, i *discordgo.InteractionCreate, text string) {
	m.respond(ctx, i, &discordgo.InteractionResponseData{
		Content:         text,
		Flags:           discordgo.MessageFlagsEphemeral,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	})
}

func (m *module) unavailable(ctx context.Context, i *discordgo.InteractionCreate, err error) {
	m.d.Log.Error("read xp", "guild", i.GuildID, "error", err)
	m.refuse(ctx, i, "Levels are unavailable right now. Try again shortly.")
}

func (m *module) respond(ctx context.Context, i *discordgo.InteractionCreate, data *discordgo.InteractionResponseData) {
	err := m.d.Discord.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: data,
	}, discordgo.WithContext(ctx))
	if err != nil {
		m.d.Log.Error("reply to command", "guild", i.GuildID, "error", err)
	}
}

// grouped formats a non-negative number with thousands separators.
func grouped(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
