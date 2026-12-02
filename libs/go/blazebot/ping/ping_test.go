package ping_test

import (
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
	"libs/go/blazebot/ping"
)

func slash(name string) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "i",
		GuildID: "1",
		Type:    discordgo.InteractionApplicationCommand,
		Data:    discordgo.ApplicationCommandInteractionData{Name: name},
	}}
}

func reply(t *testing.T, latency time.Duration) *discordgo.InteractionResponse {
	t.Helper()
	gw := bottest.NewGateway(t, ping.New())
	gw.Discord.Latency = latency
	event := slash("ping")
	gw.Send(event)

	calls := gw.Discord.CallsTo("InteractionRespond")
	if len(calls) != 1 || calls[0].Args[0] != event.Interaction {
		t.Fatalf("calls %+v", gw.Discord.Calls)
	}
	return calls[0].Args[1].(*discordgo.InteractionResponse)
}

func TestPingRepliesEphemerallyWithLatency(t *testing.T) {
	got := reply(t, 42*time.Millisecond+300*time.Microsecond)
	if got.Type != discordgo.InteractionResponseChannelMessageWithSource {
		t.Fatalf("type %v", got.Type)
	}
	if got.Data.Flags&discordgo.MessageFlagsEphemeral == 0 {
		t.Fatal("reply must be ephemeral")
	}
	if got.Data.Content != "Pong! Gateway latency: 42ms" {
		t.Fatalf("content %q", got.Data.Content)
	}
}

// Before the first heartbeat ack the difference is zero or negative.
func TestPingBeforeFirstHeartbeat(t *testing.T) {
	if got := reply(t, -time.Second).Data.Content; got != "Pong! Gateway latency: not measured yet" {
		t.Fatalf("content %q", got)
	}
}

func TestPingRegistersItsCommand(t *testing.T) {
	gw := bottest.NewGateway(t, ping.New())
	if err := gw.Router.RegisterCommands(gw.Discord, "app"); err != nil {
		t.Fatal(err)
	}
	cmds := gw.Discord.Calls[0].Args[2].([]*discordgo.ApplicationCommand)
	if len(cmds) != 1 || cmds[0].Name != "ping" || cmds[0].Description == "" {
		t.Fatalf("commands %+v", cmds)
	}
}
