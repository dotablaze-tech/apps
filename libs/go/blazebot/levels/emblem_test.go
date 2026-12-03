package levels_test

import (
	"fmt"
	"image/png"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func namedTier(level int, name string) string {
	return fmt.Sprintf(`{"level":%d,"role_id":"role%d","name":%q}`, level, level, name)
}

func emblemSection(entries ...string) string {
	return commandSection + `,"tiers":[` + strings.Join(entries, ",") + `]`
}

// wantEmblem checks that files carries the named image and nothing else, and
// that the embed shows it.
func wantEmblem(t *testing.T, name string, files []*discordgo.File, embed *discordgo.MessageEmbed) {
	t.Helper()
	filename := "tier-" + name + ".png"
	if len(files) != 1 || files[0].Name != filename || files[0].ContentType != "image/png" {
		t.Fatalf("files %+v, want %s", files, filename)
	}
	img, err := png.Decode(files[0].Reader)
	if err != nil {
		t.Fatalf("%s: %v", filename, err)
	}
	if size := img.Bounds().Size(); size.X != 256 || size.Y != 256 {
		t.Fatalf("%s is %v", filename, size)
	}
	if embed.Thumbnail == nil || embed.Thumbnail.URL != "attachment://"+filename {
		t.Fatalf("thumbnail %+v, want %s", embed.Thumbnail, filename)
	}
}

func announce(t *testing.T, section string, xp int64) *discordgo.MessageSend {
	t.Helper()
	gw, store := gateway(t, options{section: section})
	store.set(guild, user, xp-15)
	gw.Send(message("chat"))
	sends := gw.Discord.CallsTo("ChannelMessageSendComplex")
	if len(sends) != 1 {
		t.Fatalf("sends %+v", sends)
	}
	return sends[0].Args[1].(*discordgo.MessageSend)
}

func TestReachingATierAnnouncesItsEmblem(t *testing.T) {
	// The configured name matches whatever its case.
	for _, name := range []string{"Spark", "ember", "FLAME", "Blaze", "Inferno"} {
		t.Run(name, func(t *testing.T) {
			got := announce(t, emblemSection(namedTier(5, name)), level5)
			if len(got.Embeds) != 1 || got.Embeds[0].Color != 0x5ce1e6 || got.Embeds[0].Title != name+" tier" {
				t.Fatalf("embeds %+v", got.Embeds)
			}
			wantEmblem(t, strings.ToLower(name), got.Files, got.Embeds[0])
			if got.Content != "GG <@u>, you just advanced to level 5!" || got.AllowedMentions == nil {
				t.Fatalf("the ping must be unchanged: %+v", got)
			}
		})
	}
}

func TestLevelUpsWithoutAnEmblemSendTextOnly(t *testing.T) {
	cases := map[string]struct {
		section string
		xp      int64
	}{
		"below the first tier": {emblemSection(namedTier(5, "Spark")), level1},
		"past a tier":          {emblemSection(namedTier(1, "Spark")), level5},
		"another name":         {emblemSection(namedTier(5, "Regular")), level5},
		"no name":              {emblemSection(namedTier(5, "")), level5},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := announce(t, c.section, c.xp)
			if len(got.Files) != 0 || len(got.Embeds) != 0 || got.Content == "" {
				t.Fatalf("message %+v", got)
			}
		})
	}
}

func TestRankShowsTheHighestTierEmblem(t *testing.T) {
	gw, store := gateway(t, options{section: emblemSection(namedTier(10, "Ember"), namedTier(5, "Spark"), namedTier(20, "Flame"))})
	store.set(guild, user, level10)

	// Twice, since a send consumes the reader.
	for range 2 {
		got := answer(t, gw, command("chat", "rank"))
		wantEmblem(t, "ember", got.Files, got.Embeds[0])
	}
}

func TestRankWithoutAnEmblemKeepsTheAvatar(t *testing.T) {
	for name, section := range map[string]string{
		"no tier yet": emblemSection(namedTier(20, "Flame")),
		// A lower tier's emblem would claim the wrong rank.
		"unknown highest tier": emblemSection(namedTier(5, "Spark"), namedTier(10, "Regular")),
	} {
		t.Run(name, func(t *testing.T) {
			gw, store := gateway(t, options{section: section})
			store.set(guild, user, level10)
			got := answer(t, gw, command("chat", "rank"))
			if len(got.Files) != 0 || strings.HasPrefix(got.Embeds[0].Thumbnail.URL, "attachment://") {
				t.Fatalf("files %+v thumbnail %q", got.Files, got.Embeds[0].Thumbnail.URL)
			}
		})
	}
}
