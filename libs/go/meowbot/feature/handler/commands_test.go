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
