package handler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"libs/go/meowbot/util"
)

// dmInteraction mirrors what Discord sends for a direct message: no guild, no
// member, and the caller in User.
func dmInteraction(kind discordgo.InteractionType, data discordgo.InteractionData) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:    "i",
		Token: "tok",
		Type:  kind,
		User:  &discordgo.User{ID: "u"},
		Data:  data,
	}}
}

func TestCommandsInDirectMessageAreRefused(t *testing.T) {
	for _, name := range []string{"count", "highscore", "stats", "setup", "leaderboard"} {
		t.Run(name, func(t *testing.T) {
			_, sess, responses := setupHandlerTest(t)

			CommandHandler(context.Background())(sess, dmInteraction(
				discordgo.InteractionApplicationCommand,
				discordgo.ApplicationCommandInteractionData{Name: name},
			))

			got := responses()
			if len(got) != 1 || !strings.Contains(got[0], "only work in a server") {
				t.Fatalf("want one refusal, got %q", got)
			}
		})
	}
}

func TestLeaderboardButtonInDirectMessageIsIgnored(t *testing.T) {
	_, sess, responses := setupHandlerTest(t)

	ComponentHandler(context.Background())(sess, dmInteraction(
		discordgo.InteractionMessageComponent,
		discordgo.MessageComponentInteractionData{CustomID: "lb_next:1:global:total"},
	))

	if got := responses(); len(got) != 0 {
		t.Fatalf("want no response, got %q", got)
	}
}

func withGuildAccess(t *testing.T, prod bool, guilds []string) {
	t.Helper()
	prevProd, prevGuilds := util.Cfg.IsProd, util.Cfg.Whitelist.Guilds
	util.Cfg.IsProd = prod
	util.Cfg.Whitelist.Guilds = guilds
	t.Cleanup(func() {
		util.Cfg.IsProd = prevProd
		util.Cfg.Whitelist.Guilds = prevGuilds
	})
}

func TestSlashCommandHonorsGuildWhitelist(t *testing.T) {
	stored := streakRow{count: 4, lastUserID: "bo", highScore: 12, highUserID: "cy"}

	t.Run("non-production unlisted guild is silent", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, []string{"listed"})
		guild := "other"
		fake.setStreak(guild, stored)

		slash(sess, guild, "count", 0)

		if got := responses(); len(got) != 0 {
			t.Fatalf("want no response, got %q", got)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
	})

	t.Run("non-production empty whitelist allows no guild", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, nil)
		guild := "g1"
		fake.setStreak(guild, stored)

		slash(sess, guild, "count", 0)

		if got := responses(); len(got) != 0 {
			t.Fatalf("want no response, got %q", got)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
	})

	t.Run("non-production listed guild is answered", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, []string{"listed"})
		fake.setStreak("listed", stored)

		slash(sess, "listed", "count", 0)

		wantEmbed(t, oneReply(t, responses()), "📈 Meow Count", "Current meow count: **4**", blurple)
	})

	t.Run("production answers any guild", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, true, nil)
		guild := "unlisted"
		fake.setStreak(guild, stored)

		slash(sess, guild, "count", 0)

		wantEmbed(t, oneReply(t, responses()), "📈 Meow Count", "Current meow count: **4**", blurple)
	})
}

func TestSlashCommandDirectMessageHonorsMode(t *testing.T) {
	t.Run("production still refuses", func(t *testing.T) {
		_, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, true, nil)

		CommandHandler(context.Background())(sess, dmInteraction(
			discordgo.InteractionApplicationCommand,
			discordgo.ApplicationCommandInteractionData{Name: "count"},
		))

		got := responses()
		if len(got) != 1 || !strings.Contains(got[0], "only work in a server") {
			t.Fatalf("want one refusal, got %q", got)
		}
	})

	t.Run("non-production stays silent", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, []string{"listed"})

		CommandHandler(context.Background())(sess, dmInteraction(
			discordgo.InteractionApplicationCommand,
			discordgo.ApplicationCommandInteractionData{Name: "count"},
		))

		if got := responses(); len(got) != 0 {
			t.Fatalf("want no response, got %q", got)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
	})
}

func TestLeaderboardButtonHonorsGuildWhitelist(t *testing.T) {
	press := func(sess *discordgo.Session, guildID string) {
		ComponentHandler(context.Background())(sess, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
			ID:      "i",
			Token:   "tok",
			Type:    discordgo.InteractionMessageComponent,
			GuildID: guildID,
			Member:  &discordgo.Member{User: &discordgo.User{ID: "ada"}},
			Data:    discordgo.MessageComponentInteractionData{CustomID: "lb_next:1:guild:total"},
		}})
	}

	t.Run("non-production unlisted guild is silent", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, []string{"listed"})
		fake.stub = board("")

		press(sess, "other")

		if got := responses(); len(got) != 0 {
			t.Fatalf("want no response, got %q", got)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
	})

	t.Run("non-production listed guild is answered", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, false, []string{"listed"})
		fake.stub = board("")

		press(sess, "listed")

		r := oneReply(t, responses())
		if r.Type != int(discordgo.InteractionResponseUpdateMessage) || len(r.Data.Embeds) != 1 {
			t.Fatalf("want the message updated, got %+v", r)
		}
	})

	t.Run("production answers any guild", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		withGuildAccess(t, true, nil)
		fake.stub = board("")

		press(sess, "unlisted")

		r := oneReply(t, responses())
		if r.Type != int(discordgo.InteractionResponseUpdateMessage) || len(r.Data.Embeds) != 1 {
			t.Fatalf("want the message updated, got %+v", r)
		}
	})
}

func TestRegisterCommandsLimitsGlobalCommandsToServers(t *testing.T) {
	_, sess, bodies := setupHandlerTest(t)
	sess.State.User = &discordgo.User{ID: "app"}

	register := func(prod bool) []map[string]any {
		util.Cfg.IsProd = prod
		before := len(bodies())
		if err := RegisterCommands(sess); err != nil && prod {
			// The stub answers without a body, which ends registration after
			// the first command; that request is all this test needs.
			t.Logf("register: %v", err)
		}
		var out []map[string]any
		for _, b := range bodies()[before:] {
			var m map[string]any
			if err := json.Unmarshal([]byte(b), &m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
		return out
	}

	prevGuilds := util.Cfg.Whitelist.Guilds
	util.Cfg.Whitelist.Guilds = []string{"g"}
	t.Cleanup(func() { util.Cfg.Whitelist.Guilds = prevGuilds })

	global := register(true)
	if len(global) == 0 {
		t.Fatal("no global command registered")
	}
	for _, c := range global {
		ctxs, _ := c["contexts"].([]any)
		if len(ctxs) != 1 || ctxs[0] != float64(discordgo.InteractionContextGuild) {
			t.Errorf("%v: contexts = %v, want servers only", c["name"], c["contexts"])
		}
	}
	for _, c := range register(false) {
		if _, set := c["contexts"]; set {
			t.Errorf("%v: contexts is only valid on global commands", c["name"])
		}
	}
}
