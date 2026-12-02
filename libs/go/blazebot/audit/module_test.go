package audit

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
)

func join(guild, id string) *discordgo.GuildMemberAdd {
	return &discordgo.GuildMemberAdd{Member: &discordgo.Member{GuildID: guild, User: &discordgo.User{ID: id}}}
}

func TestOffWithoutASection(t *testing.T) {
	for _, cfg := range []string{``, `{"guilds":{"1":{}}}`, `{"guilds":{"1":{"audit":{}}}}`, `{"guilds":{"1":{"audit":7}}}`} {
		h := newHarnessWith(t, bottest.Options{GuildsJSON: cfg})
		h.gw.Send(join(guildID, "5"))
		h.gw.Send(&discordgo.MessageCreate{Message: h.message("10", chat, "x", user())})
		h.timers.expire()
		h.none()
		if len(h.store.rows) != 0 {
			t.Fatalf("%q cached %+v", cfg, h.store.rows)
		}
	}
}

func TestFullQueueDropsInsteadOfBlocking(t *testing.T) {
	h := newHarness(t)
	for i := range queueSize + 5 {
		h.gw.Send(join(guildID, strconv.Itoa(i+1)))
	}
	if got := len(h.posts()); got != queueSize {
		t.Fatalf("posted %d", got)
	}
}

func TestShutdownFlushesHeldAndQueuedPosts(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(join(guildID, "5"))
	h.gw.Send(&discordgo.GuildMemberRemove{Member: &discordgo.Member{GuildID: guildID, User: user()}})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() { done <- h.m.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	if got := len(h.gw.Discord.CallsTo("ChannelMessageSendComplex")); got != 2 {
		t.Fatalf("posted %d", got)
	}
}

func TestPurgeAppliesEachGuildsRetention(t *testing.T) {
	h := newHarnessWith(t, bottest.Options{
		Cfg: config.App{WhitelistedGuilds: []string{"1", "2"}},
		GuildsJSON: `{"guilds":{
			"1":{"audit":{"channel_id":"900"}},
			"2":{"audit":{"channel_id":"900","retention_days":30}}}}`,
	})
	age := func(id, guild string, days int) {
		h.store.rows[id] = Message{ID: id, GuildID: guild, CreatedAt: h.gw.Now().Add(-time.Duration(days) * 24 * time.Hour)}
	}
	age("fresh", "1", 6)
	age("expired", "1", 8)
	age("kept", "2", 8)
	age("old", "2", 31)
	// Rows of a guild no longer configured still age out.
	age("orphan", "9", 31)
	age("recent-orphan", "9", 8)

	h.m.purge(t.Context())

	if got := h.store.ids(); !slices.Equal(got, []string{"fresh", "kept", "recent-orphan"}) {
		t.Fatalf("left %q", got)
	}
}

func TestOffEverywhereStillAgesOutCachedMessages(t *testing.T) {
	h := newHarnessWith(t, bottest.Options{})
	h.store.rows["old"] = Message{ID: "old", GuildID: guildID, CreatedAt: h.gw.Now().AddDate(0, 0, -8)}

	h.m.purge(t.Context())

	if len(h.store.rows) != 0 {
		t.Fatalf("left %+v", h.store.rows)
	}
}
