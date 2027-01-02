package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
)

// twoLogsJSON is the staff log (public channels) plus the Board log (all).
const twoLogsJSON = `{"guilds":{"1":{"audit":{
	"outputs":[{"channel_id":"900","scope":"public"},{"channel_id":"902","scope":"all"}],
	"ignored_channel_ids":["901"],"private_channel_ids":["904"]}}}}`

func newTwoLogs(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, bottest.Options{GuildsJSON: twoLogsJSON})
}

// channels lists, sorted, the channels anything was posted to.
func channels(sent map[string][]*discordgo.MessageEmbed) []string {
	var out []string
	for ch, embeds := range sent {
		if len(embeds) > 0 {
			out = append(out, ch)
		}
	}
	slices.Sort(out)
	return out
}

func TestPrivateDeleteReachesOnlyTheFullLog(t *testing.T) {
	h := newTwoLogs(t)
	h.gw.Send(&discordgo.MessageCreate{Message: h.message("10", secretCh, "board only", user())})
	h.remove("10", secretCh)
	h.timers.expire()

	sent := h.sent()
	if got := channels(sent); !slices.Equal(got, []string{boardCh}) {
		t.Fatalf("posted to %q", got)
	}
	if !strings.Contains(sent[boardCh][0].Description, "board only") {
		t.Fatalf("got %s", dump(sent[boardCh]))
	}
	if len(h.store.rows) != 0 {
		t.Fatalf("copy kept: %+v", h.store.rows)
	}
}

func TestPublicDeleteReachesBothLogs(t *testing.T) {
	h := newTwoLogs(t)
	h.send("10", "everyone sees this")
	h.remove("10", chat)
	h.timers.expire()

	sent := h.sent()
	if got := channels(sent); !slices.Equal(got, []string{logCh, boardCh}) {
		t.Fatalf("posted to %q", got)
	}
	for _, ch := range []string{logCh, boardCh} {
		if len(sent[ch]) != 1 || !strings.Contains(sent[ch][0].Description, "everyone sees this") {
			t.Fatalf("%s got %s", ch, dump(sent[ch]))
		}
	}
	if len(h.store.rows) != 0 {
		t.Fatalf("copy kept: %+v", h.store.rows)
	}
}

func TestServerEventsReachEveryLog(t *testing.T) {
	h := newTwoLogs(t)
	h.gw.Send(join(guildID, "5"))
	h.gw.Send(&discordgo.GuildRoleDelete{GuildID: guildID, RoleID: liveRole})
	h.timers.expire()

	sent := h.sent()
	for _, ch := range []string{logCh, boardCh} {
		if len(sent[ch]) != 2 {
			t.Fatalf("%s got %s", ch, dump(sent[ch]))
		}
	}
}

func TestEachLogShowsOnlyWhatItsReadersMaySee(t *testing.T) {
	h := newTwoLogs(t)
	h.thread("910", chat, discordgo.ChannelTypeGuildPrivateThread)
	h.thread("911", secretCh, discordgo.ChannelTypeGuildPublicThread)
	h.thread("912", optInCh, discordgo.ChannelTypeGuildPublicThread)
	h.thread("914", "404", discordgo.ChannelTypeGuildPublicThread)
	h.thread("915", boardCh, discordgo.ChannelTypeGuildPublicThread)
	both, board := []string{logCh, boardCh}, []string{boardCh}
	for _, tc := range []struct {
		name, channel string
		want          []string
	}{
		{"public channel", chat, both},
		{"private thread", "910", board},
		{"@everyone denied", secretCh, board},
		{"thread of an @everyone-denied parent", "911", board},
		{"opted-in private channel", optInCh, both},
		{"thread of an opted-in channel", "912", both},
		{"ignored channel", ignoredCh, nil},
		{"staff log channel", logCh, nil},
		{"Board log channel", boardCh, nil},
		{"thread of a log channel", "915", nil},
		{"thread of an unknown parent", "914", nil},
		{"unknown channel", "405", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "20" + tc.channel
			h.gw.Send(&discordgo.MessageCreate{Message: h.message(id, tc.channel, "x", user())})
			_, cached := h.store.rows[id]
			h.remove(id, tc.channel)
			h.timers.expire()
			if got := channels(h.sent()); !slices.Equal(got, tc.want) {
				t.Fatalf("posted to %q, want %q", got, tc.want)
			}
			if cached != (tc.want != nil) {
				t.Fatalf("cached %v", cached)
			}
		})
	}
}

func TestOutputsConfig(t *testing.T) {
	for _, tc := range []struct {
		name, audit string
		want        []string
		all         []bool
		warn        string
	}{
		{"legacy channel_id is one public log", `{"channel_id":"900"}`, []string{"900"}, []bool{false}, ""},
		{"channel_id and outputs combine", `{"channel_id":"900","outputs":[{"channel_id":"902","scope":"all"}]}`,
			[]string{"900", "902"}, []bool{false, true}, ""},
		{"scope defaults to public", `{"outputs":[{"channel_id":"902"}]}`, []string{"902"}, []bool{false}, ""},
		{"unknown scope is public", `{"outputs":[{"channel_id":"902","scope":"everything"}]}`,
			[]string{"902"}, []bool{false}, "unknown audit output scope"},
		{"a channel listed twice keeps the first", `{"channel_id":"900","outputs":[{"channel_id":"900","scope":"all"}]}`,
			[]string{"900"}, []bool{false}, "listed twice"},
		{"an output without a channel is skipped", `{"outputs":[{"scope":"all"},{"channel_id":"902","scope":"all"}]}`,
			[]string{"902"}, []bool{true}, "no channel_id"},
		{"no channel at all", `{"outputs":[]}`, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg settings
			if err := json.Unmarshal([]byte(tc.audit), &cfg); err != nil {
				t.Fatal(err)
			}
			var warned []string
			var got []string
			var all []bool
			for _, s := range sinksOf(cfg, func(msg string, _ ...any) { warned = append(warned, msg) }) {
				got, all = append(got, s.channelID), append(all, s.all)
			}
			if !slices.Equal(got, tc.want) || !slices.Equal(all, tc.all) {
				t.Fatalf("logs %q all %v, want %q %v", got, all, tc.want, tc.all)
			}
			if w := strings.Join(warned, "; "); tc.warn == "" && w != "" || !strings.Contains(w, tc.warn) {
				t.Fatalf("warned %q, want %q", w, tc.warn)
			}
		})
	}
}

func TestNoLogChannelTurnsTheModuleOff(t *testing.T) {
	h := newHarnessWith(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"audit":{"outputs":[{"scope":"all"}]}}}}`})
	h.send("10", "x")
	h.gw.Send(join(guildID, "5"))
	h.timers.expire()
	if got := channels(h.sent()); len(got) != 0 || len(h.store.rows) != 0 {
		t.Fatalf("posted to %q, cached %+v", got, h.store.rows)
	}
}

func TestOneFullQueueDoesNotStarveTheOtherLog(t *testing.T) {
	h := newTwoLogs(t)
	staff := h.m.everyLog(guildID)[0]
	for range queueSize {
		staff.queue <- logEntry{embed: &discordgo.MessageEmbed{}}
	}
	h.send("10", "x")
	h.remove("10", chat)
	h.timers.expire()

	sent := h.sent()
	if len(sent[boardCh]) != 1 || len(sent[logCh]) != queueSize {
		t.Fatalf("staff %d, Board %d", len(sent[logCh]), len(sent[boardCh]))
	}
	// The staff post was dropped, so the copy stays until retention.
	if _, ok := h.store.rows["10"]; !ok {
		t.Fatal("copy forgotten though one log never got the post")
	}
}

// failingIn fails every post to one channel.
type failingIn struct {
	bot.Discord
	channel string
}

func (f failingIn) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	if channelID == f.channel {
		return nil, errors.New("missing access")
	}
	return f.Discord.ChannelMessageSendComplex(channelID, data, options...)
}

func TestCopyIsKeptUntilEveryLogHasPosted(t *testing.T) {
	h := newTwoLogs(t)
	h.m.d.Discord = failingIn{Discord: h.gw.Discord, channel: logCh}
	h.send("10", "x")
	h.remove("10", chat)
	h.timers.expire()

	if got := channels(h.sent()); !slices.Equal(got, []string{boardCh}) {
		t.Fatalf("posted to %q", got)
	}
	if _, ok := h.store.rows["10"]; !ok {
		t.Fatal("copy forgotten though the staff post failed")
	}
}

// openBoard takes the @everyone deny off the Board log and gives @everyone View
// Channel in the server.
func (h *harness) openBoard() {
	h.t.Helper()
	h.gw.Send(&discordgo.GuildRoleUpdate{GuildRole: &discordgo.GuildRole{
		GuildID: guildID,
		Role:    &discordgo.Role{ID: guildID, Name: "@everyone", Permissions: discordgo.PermissionViewChannel},
	}})
	h.setOverwrites(boardCh, []*discordgo.PermissionOverwrite{})
}

func (h *harness) setOverwrites(channelID string, o []*discordgo.PermissionOverwrite) {
	h.t.Helper()
	h.gw.Send(&discordgo.ChannelUpdate{Channel: &discordgo.Channel{
		ID: channelID, GuildID: guildID, Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: o,
	}})
}

// captureLog holds what the module logs from here on.
func (h *harness) captureLog() *bytes.Buffer {
	out := &bytes.Buffer{}
	h.m.d.Log = slog.New(slog.NewTextHandler(out, nil))
	return out
}

func (h *harness) deleted(id, channel string) map[string][]*discordgo.MessageEmbed {
	h.t.Helper()
	h.gw.Send(&discordgo.MessageCreate{Message: h.message(id, channel, "x", user())})
	h.remove(id, channel)
	h.timers.expire()
	return h.sent()
}

func TestFullLogEveryoneCanViewIsRefused(t *testing.T) {
	h := newTwoLogs(t)
	out := h.captureLog()
	h.openBoard()

	if got := channels(h.deleted("10", chat)); !slices.Equal(got, []string{logCh}) {
		t.Fatalf("posted to %q", got)
	}
	if got := channels(h.deleted("11", secretCh)); len(got) != 0 {
		t.Fatalf("private message posted to %q", got)
	}
	if _, ok := h.store.rows["11"]; !ok {
		t.Fatal("copy forgotten though no log got it")
	}
	if n := strings.Count(out.String(), "level=ERROR"); n != 1 {
		t.Fatalf("want one error, got %d: %s", n, out)
	}

	h.setOverwrites(boardCh, hidden(guildID))
	if got := channels(h.deleted("12", chat)); !slices.Equal(got, []string{logCh, boardCh}) {
		t.Fatalf("hidden again, posted to %q", got)
	}
}

func TestFullLogIsCheckedWhenTheGuildArrives(t *testing.T) {
	for _, tc := range []struct {
		name, channel string
		everyone      int64
		overwrites    []*discordgo.PermissionOverwrite
		refused       bool
	}{
		{"open to the server", boardCh, discordgo.PermissionViewChannel, nil, true},
		{"open by channel overwrite", boardCh, 0, []*discordgo.PermissionOverwrite{{
			ID: guildID, Type: discordgo.PermissionOverwriteTypeRole, Allow: discordgo.PermissionViewChannel,
		}}, true},
		{"denied on the channel", boardCh, discordgo.PermissionViewChannel, hidden(guildID), false},
		{"never granted", boardCh, 0, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTwoLogs(t)
			out := h.captureLog()
			h.gw.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{
				ID:    guildID,
				Roles: []*discordgo.Role{{ID: guildID, Permissions: tc.everyone}},
				Channels: []*discordgo.Channel{
					{ID: tc.channel, Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: tc.overwrites},
				},
			}})
			if got := strings.Contains(out.String(), "level=ERROR"); got != tc.refused {
				t.Fatalf("refused %v, want %v: %s", got, tc.refused, out)
			}
		})
	}
}

// A mistyped id, or one from another server, cannot be shown to be private.
func TestFullLogOutsideTheGuildIsRefused(t *testing.T) {
	h := newHarnessWith(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"audit":{
		"outputs":[{"channel_id":"900"},{"channel_id":"404","scope":"all"}]}}}}`})
	if got := channels(h.deleted("10", chat)); !slices.Equal(got, []string{logCh}) {
		t.Fatalf("posted to %q", got)
	}
}
