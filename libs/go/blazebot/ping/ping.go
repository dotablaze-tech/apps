// Package ping provides the /ping slash command.
package ping

import (
	"context"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

type module struct{}

// New returns the ping module.
func New() bot.Module { return module{} }

func (module) Name() string { return "ping" }

func (module) Init(r *bot.Router, d bot.Deps) error {
	r.Command(&discordgo.ApplicationCommand{
		Name:        "ping",
		Description: "Check that the bot is alive and how fast it is",
	}, func(ctx context.Context, i *discordgo.InteractionCreate) {
		latency := "not measured yet"
		if l := d.Discord.HeartbeatLatency(); l > 0 {
			latency = l.Round(time.Millisecond).String()
		}
		err := d.Discord.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content: "Pong! Gateway latency: " + latency,
				Flags:   discordgo.MessageFlagsEphemeral,
			},
		}, discordgo.WithContext(ctx))
		if err != nil {
			d.Log.Error("reply to /ping", "error", err)
		}
	})
	return nil
}
