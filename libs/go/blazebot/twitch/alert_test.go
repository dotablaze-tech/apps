package twitch

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

var now = time.Date(2026, 11, 29, 8, 39, 0, 0, time.UTC)

func liveStream() stream {
	return stream{
		ID:           "42",
		UserLogin:    "dotablaze",
		UserName:     "Dotablaze",
		GameName:     "Fortnite",
		Title:        "Fortnite Treasure Hours | !discord !socials !tc26",
		ViewerCount:  7,
		StartedAt:    time.Date(2026, 11, 29, 8, 38, 0, 0, time.UTC),
		ThumbnailURL: "https://static-cdn.jtvnw.net/previews-ttv/live_user_dotablaze-{width}x{height}.jpg",
	}
}

var profile = user{DisplayName: "Dotablaze", ProfileImageURL: "https://img/p.png"}

func encoded(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFullAlert(t *testing.T) {
	got := alert(subscription{Login: "dotablaze", PingRoleID: "55", Style: styleFull}, liveStream(), profile, now)

	want := "🎮 Dotablaze is now LIVE on Twitch! 🌟\n" +
		"🔥 Fortnite - Fortnite Treasure Hours | !discord !socials !tc26 🔥\n" +
		"📺 Come join the action and hang out: https://twitch.tv/dotablaze\n" +
		"🚀 Don’t miss out—click the link and join the fun!\n" +
		"<@&55>"
	if got.Content != want {
		t.Fatalf("content:\n%s\nwant:\n%s", got.Content, want)
	}

	wantMentions := `{"parse":[],"roles":["55"],"replied_user":false}`
	if m := encoded(t, got.AllowedMentions); m != wantMentions {
		t.Fatalf("allowed mentions %s", m)
	}

	wantEmbeds := encoded(t, []*discordgo.MessageEmbed{{
		Author: &discordgo.MessageEmbedAuthor{
			Name:    "Dotablaze is now live on Twitch!",
			URL:     "https://twitch.tv/dotablaze",
			IconURL: "https://img/p.png",
		},
		Title: "Fortnite Treasure Hours | !discord !socials !tc26",
		URL:   "https://twitch.tv/dotablaze",
		Color: 0x9146FF,
		Fields: []*discordgo.MessageEmbedField{
			{Name: "Game", Value: "Fortnite", Inline: true},
			{Name: "Viewers", Value: "7", Inline: true},
		},
		Image: &discordgo.MessageEmbedImage{URL: "attachment://banner-live.jpg"},
		Thumbnail: &discordgo.MessageEmbedThumbnail{
			URL: "https://static-cdn.jtvnw.net/previews-ttv/live_user_dotablaze-1280x720.jpg?t=1795941540",
		},
		Footer:    &discordgo.MessageEmbedFooter{Text: "twitch.tv"},
		Timestamp: "2026-11-29T08:38:00Z",
	}})
	if e := encoded(t, got.Embeds); e != wantEmbeds {
		t.Fatalf("embeds:\n%s\nwant:\n%s", e, wantEmbeds)
	}

	if len(got.Files) != 1 || got.Files[0].Name != "banner-live.jpg" || got.Files[0].ContentType != "image/jpeg" {
		t.Fatalf("files %+v", got.Files)
	}

	wantComponents := encoded(t, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: "Watch Stream", Style: discordgo.LinkButton, URL: "https://twitch.tv/dotablaze"},
	}}})
	if c := encoded(t, got.Components); c != wantComponents {
		t.Fatalf("components %s", c)
	}
}

// Stream titles are the broadcaster's free text and must never ping anyone.
func TestFullAlertWithoutPingRoleMentionsNobody(t *testing.T) {
	s := liveStream()
	s.Title = "@everyone <@&999>"
	got := alert(subscription{Login: "dotablaze", Style: styleFull}, s, profile, now)

	if m := encoded(t, got.AllowedMentions); m != `{"parse":[],"replied_user":false}` {
		t.Fatalf("allowed mentions %s", m)
	}
	if !strings.HasSuffix(got.Content, "join the fun!") {
		t.Fatalf("content %q", got.Content)
	}
}

// Discord rejects an embed with an empty field value.
func TestFullAlertWithoutGameOrTitle(t *testing.T) {
	s := liveStream()
	s.GameName, s.Title = "", ""
	got := alert(subscription{Login: "dotablaze", Style: styleFull}, s, profile, now)

	if strings.Contains(got.Content, "🔥") {
		t.Fatalf("content %q", got.Content)
	}
	e := got.Embeds[0]
	if e.Title != "Dotablaze on Twitch" || len(e.Fields) != 1 || e.Fields[0].Name != "Viewers" {
		t.Fatalf("embed %s", encoded(t, e))
	}

	s.Title = "Just chatting"
	got = alert(subscription{Login: "dotablaze", Style: styleFull}, s, profile, now)
	if !strings.Contains(got.Content, "\n🔥 Just chatting 🔥\n") {
		t.Fatalf("content %q", got.Content)
	}
}

func TestBannerIsAnImage(t *testing.T) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(banner))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 1280 || cfg.Height != 720 {
		t.Fatalf("banner is %dx%d", cfg.Width, cfg.Height)
	}
}

// A reader is drained by the send, so a shared one would upload nothing later.
func TestEveryFullAlertCarriesTheWholeBanner(t *testing.T) {
	for range 2 {
		got := alert(subscription{Login: "dotablaze", Style: styleFull}, liveStream(), profile, now)
		b, err := io.ReadAll(got.Files[0].Reader)
		if err != nil || !bytes.Equal(b, banner) {
			t.Fatalf("read %d of %d bytes: %v", len(b), len(banner), err)
		}
	}
}

// An edit that leaves Attachments unset keeps the uploaded banner. Setting it,
// even to an empty list, replaces what the message holds.
func TestAnEditWithoutAttachmentsKeepsTheBanner(t *testing.T) {
	edit := discordgo.NewMessageEdit("10", "1").SetEmbeds(
		alert(subscription{Login: "dotablaze", Style: styleFull}, liveStream(), profile, now).Embeds)

	if body := encoded(t, edit); strings.Contains(body, `"attachments"`) || !strings.Contains(body, "attachment://banner-live.jpg") {
		t.Fatalf("edit %s", body)
	}
}

func TestCompactAlert(t *testing.T) {
	s := liveStream()
	s.UserLogin, s.UserName, s.GameName = "imnoura", "ImNoura", "VALORANT"
	got := alert(subscription{Login: "imnoura", PingRoleID: "55", Style: styleCompact}, s, user{DisplayName: "ImNoura"}, now)

	want := "🎥 ImNoura is now live on Twitch! (imnoura)\n" +
		"🔗 Watch here: https://www.twitch.tv/imnoura\n" +
		"🕹️ Playing: VALORANT"
	if got.Content != want {
		t.Fatalf("content %q", got.Content)
	}
	if m := encoded(t, got.AllowedMentions); m != `{"parse":[],"replied_user":false}` {
		t.Fatalf("allowed mentions %s", m)
	}
	if len(got.Embeds) != 0 || len(got.Components) != 0 || len(got.Files) != 0 {
		t.Fatal("compact relies on Discord's own link preview")
	}

	s.GameName = ""
	if got := alert(subscription{Login: "imnoura", Style: styleCompact}, s, user{DisplayName: "ImNoura"}, now); strings.Contains(got.Content, "Playing") {
		t.Fatalf("content %q", got.Content)
	}
}
