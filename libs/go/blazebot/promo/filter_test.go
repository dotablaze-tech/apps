package promo_test

import (
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// A presence usually lists a custom status or a game beside the stream.
func TestOnlyTheStreamingActivityCounts(t *testing.T) {
	status := &discordgo.Activity{Type: discordgo.ActivityTypeCustom, Name: "hi"}
	game := &discordgo.Activity{Type: discordgo.ActivityTypeGame, URL: "https://www.twitch.tv/other"}

	f := ready(t)
	p := presence(user, "")
	p.Activities = []*discordgo.Activity{game}
	f.Send(p)
	f.wantPosts(0)

	p = presence(user, "https://www.twitch.tv/ada")
	p.Activities = append([]*discordgo.Activity{status, game}, p.Activities...)
	f.Send(p)
	if got := f.post().Content; !strings.HasSuffix(got, "https://www.twitch.tv/ada") {
		t.Fatalf("content %q", got)
	}
}

func TestMemberWhoCannotBeReadIsNotPosted(t *testing.T) {
	f := setup(t, enabled)
	// Neither cached nor known to Discord, so there is no name or bot flag.
	f.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild}})
	f.live()
	f.wantPosts(0)
	if !f.store.last.IsZero() {
		t.Fatal("the cooldown was claimed for a post that never happened")
	}
}

// A stream missing from a reloaded guild is treated like any dropped presence:
// coming straight back is the same stream.
func TestStreamBackSoonAfterAReloadIsNotNew(t *testing.T) {
	f := setup(t, enabled)
	f.Send(guildCreate(true))
	f.Send(guildCreate(false))
	f.Advance(29 * time.Minute)
	f.live()
	f.wantPosts(0)
}
