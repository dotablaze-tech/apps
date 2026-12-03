package twitch

import (
	"bytes"
	"cmp"
	_ "embed"
	"strconv"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	purple     = 0x9146FF
	bannerName = "banner-live.jpg"
)

//go:embed assets/banner-live.jpg
var banner []byte

// alert builds the go-live post for s.
func alert(sub subscription, s stream, u user, now time.Time) *discordgo.MessageSend {
	name := cmp.Or(u.DisplayName, s.UserName)
	// Titles and game names are free text from Twitch, so nothing is parsed
	// out of the content as a mention; the ping role is allowed explicitly.
	mentions := &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}
	if sub.Style == styleCompact {
		return compactAlert(sub, s, name, mentions)
	}

	link := "https://twitch.tv/" + sub.Login
	lines := []string{"🎮 " + name + " is now LIVE on Twitch! 🌟"}
	if headline := joinNonEmpty(" - ", s.GameName, s.Title); headline != "" {
		lines = append(lines, "🔥 "+headline+" 🔥")
	}
	lines = append(lines,
		"📺 Come join the action and hang out: "+link,
		"🚀 Don’t miss out—click the link and join the fun!")
	if sub.PingRoleID != "" {
		lines = append(lines, "<@&"+sub.PingRoleID+">")
		mentions.Roles = []string{sub.PingRoleID}
	}

	embed := &discordgo.MessageEmbed{
		Author: &discordgo.MessageEmbedAuthor{
			Name:    name + " is now live on Twitch!",
			URL:     link,
			IconURL: u.ProfileImageURL,
		},
		Title:  cmp.Or(s.Title, name+" on Twitch"),
		URL:    link,
		Color:  purple,
		Image:  &discordgo.MessageEmbedImage{URL: "attachment://" + bannerName},
		Footer: &discordgo.MessageEmbedFooter{Text: "twitch.tv"},
	}
	// Discord rejects empty field values.
	if s.GameName != "" {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{Name: "Game", Value: s.GameName, Inline: true})
	}
	embed.Fields = append(embed.Fields,
		&discordgo.MessageEmbedField{Name: "Viewers", Value: strconv.Itoa(s.ViewerCount), Inline: true})
	if s.ThumbnailURL != "" {
		// Twitch reuses the preview URL for every stream, so without a unique
		// query Discord shows the image it cached last time.
		thumbnail := strings.NewReplacer("{width}", "1280", "{height}", "720").Replace(s.ThumbnailURL)
		embed.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: thumbnail + "?t=" + strconv.FormatInt(now.Unix(), 10)}
	}
	if !s.StartedAt.IsZero() {
		embed.Timestamp = s.StartedAt.UTC().Format(time.RFC3339)
	}

	return &discordgo.MessageSend{
		Content:         strings.Join(lines, "\n"),
		Embeds:          []*discordgo.MessageEmbed{embed},
		Files:           []*discordgo.File{{Name: bannerName, ContentType: "image/jpeg", Reader: bytes.NewReader(banner)}},
		AllowedMentions: mentions,
		Components: []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{Label: "Watch Stream", Style: discordgo.LinkButton, URL: link},
		}}},
	}
}

// compactAlert sends no embed, leaving Discord to preview the link.
func compactAlert(sub subscription, s stream, name string, mentions *discordgo.MessageAllowedMentions) *discordgo.MessageSend {
	lines := []string{
		"🎥 " + name + " is now live on Twitch! (" + sub.Login + ")",
		"🔗 Watch here: https://www.twitch.tv/" + sub.Login,
	}
	if s.GameName != "" {
		lines = append(lines, "🕹️ Playing: "+s.GameName)
	}
	return &discordgo.MessageSend{Content: strings.Join(lines, "\n"), AllowedMentions: mentions}
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
