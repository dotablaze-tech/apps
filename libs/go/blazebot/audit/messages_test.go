package audit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
)

func (h *harness) message(id, channel, content string, author *discordgo.User) *discordgo.Message {
	return &discordgo.Message{
		ID: id, GuildID: guildID, ChannelID: channel, Content: content, Author: author, Timestamp: h.gw.Now(),
	}
}

func (h *harness) send(id, content string) {
	h.gw.Send(&discordgo.MessageCreate{Message: h.message(id, chat, content, user())})
}

func (h *harness) edit(id, content string) {
	m := h.message(id, chat, content, user())
	now := h.gw.Now()
	m.EditedTimestamp = &now
	h.gw.Send(&discordgo.MessageUpdate{Message: m})
}

func (h *harness) remove(id, channel string) {
	h.gw.Send(&discordgo.MessageDelete{Message: &discordgo.Message{ID: id, GuildID: guildID, ChannelID: channel}})
}

func TestEditLogsBeforeAndAfterAndUpdatesTheCache(t *testing.T) {
	h := newHarness(t)
	h.send("10", "helo")
	h.none()
	h.edit("10", "hello")
	e := h.post()
	h.check(e, "noura", "**Message edited in <#500>** [Jump to message](https://discord.com/channels/1/500/10)",
		colorOrange, "10")
	if field(e, "Before") != "helo" || field(e, "After") != "hello" {
		t.Fatalf("fields %s", dump([]*discordgo.MessageEmbed{e}))
	}
	if row := h.store.rows["10"]; row.Content != "hello" || row.EditedAt == nil {
		t.Fatalf("row %+v", row)
	}
}

func TestEmbedOnlyUpdatesAreSkipped(t *testing.T) {
	h := newHarness(t)
	h.send("10", "https://example.com")
	// Link unfurl: same content, no edit time.
	h.gw.Send(&discordgo.MessageUpdate{Message: h.message("10", chat, "https://example.com", user())})
	// Unfurl of an edited message: same content again.
	h.edit("10", "https://example.com")
	// Partial payload with no author.
	h.gw.Send(&discordgo.MessageUpdate{Message: h.message("10", chat, "", nil)})
	h.none()
}

func TestUncachedEditSaysSoAndStartsCaching(t *testing.T) {
	h := newHarness(t)
	h.edit("11", "new")
	e := h.post()
	if field(e, "Before") != "*not cached*" || field(e, "After") != "new" {
		t.Fatalf("got %s", dump([]*discordgo.MessageEmbed{e}))
	}
	if h.store.rows["11"].Content != "new" {
		t.Fatalf("rows %+v", h.store.rows)
	}
}

// Pinning an old, once-edited message resends it with its old edit time.
func TestUncachedUpdateWithAStaleEditTimeIsSkipped(t *testing.T) {
	h := newHarness(t)
	m := h.message("11", chat, "old", user())
	then := h.gw.Now().Add(-time.Hour)
	m.EditedTimestamp = &then
	h.gw.Send(&discordgo.MessageUpdate{Message: m})
	h.none()
}

func TestDeleteLogsCachedContentThenForgetsIt(t *testing.T) {
	h := newHarness(t)
	m := h.message("10", chat, "secret plans", user())
	m.Attachments = []*discordgo.MessageAttachment{{Filename: "map.png", URL: "https://cdn/map.png"}}
	h.gw.Send(&discordgo.MessageCreate{Message: m})
	h.remove("10", chat)
	h.none()
	h.timers.expire()
	e := h.post()
	h.check(e, "noura", "**Message sent by <@"+userID+"> deleted in <#500>**\nsecret plans", colorRed, "10")
	if field(e, "Attachments") != "map.png" {
		t.Fatalf("got %s", dump([]*discordgo.MessageEmbed{e}))
	}
	if len(h.store.rows) != 0 {
		t.Fatalf("rows %+v", h.store.rows)
	}
}

func TestModeratorDeleteNamesTheModerator(t *testing.T) {
	h := newHarness(t)
	h.send("10", "rude")
	h.remove("10", chat)
	other := entry(discordgo.AuditLogActionMessageDelete, "2", userID)
	other.Options = &discordgo.AuditLogOptions{ChannelID: "elsewhere"}
	h.gw.Send(other)
	h.none()
	del := entry(discordgo.AuditLogActionMessageDelete, modID, userID)
	del.Options = &discordgo.AuditLogOptions{ChannelID: chat, Count: "1"}
	h.gw.Send(del)
	h.check(h.post(), "noura", "**Message sent by <@"+userID+"> deleted in <#500>** by <@"+modID+">\nrude", colorRed, "10")
}

func TestUncachedDeleteSaysSoAtOnce(t *testing.T) {
	h := newHarness(t)
	h.remove("12", chat)
	h.check(h.post(), "Message Deleted",
		"**Message deleted in <#500>**\nThe message was not cached, so its author and content are unknown.", colorRed, "12")
}

func TestBulkDelete(t *testing.T) {
	h := newHarness(t)
	h.send("10", "a")
	h.send("11", "b")
	h.send("12", "c")
	h.gw.Send(&discordgo.MessageDeleteBulk{GuildID: guildID, ChannelID: chat, Messages: []string{"10", "11"}})
	h.gw.Send(entry(discordgo.AuditLogActionMessageBulkDelete, modID, chat))
	h.check(h.post(), "Blazes / Bulk Message Delete", "**2 messages deleted in <#500>** by <@"+modID+">", colorRed, chat)
	if got := h.store.ids(); !slices.Equal(got, []string{"12"}) {
		t.Fatalf("ids %q", got)
	}
}

func TestIgnoredChannelsAndLogChannel(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.ThreadCreate{Channel: &discordgo.Channel{
		ID: "902", GuildID: guildID, ParentID: ignoredCh, Type: discordgo.ChannelTypeGuildPublicThread,
	}})
	for i, channel := range []string{ignoredCh, logCh, "902"} {
		id := []string{"20", "21", "22"}[i]
		h.gw.Send(&discordgo.MessageCreate{Message: h.message(id, channel, "x", user())})
		m := h.message(id, channel, "y", user())
		now := h.gw.Now()
		m.EditedTimestamp = &now
		h.gw.Send(&discordgo.MessageUpdate{Message: m})
		h.remove(id, channel)
		h.gw.Send(&discordgo.MessageDeleteBulk{GuildID: guildID, ChannelID: channel, Messages: []string{id}})
	}
	h.timers.expire()
	h.none()
	if len(h.store.rows) != 0 {
		t.Fatalf("rows %+v", h.store.rows)
	}
}

func TestOwnMessagesAreIgnoredButOtherBotsAreNot(t *testing.T) {
	h := newHarness(t)
	me := &discordgo.User{ID: selfID, Bot: true}
	h.gw.Send(&discordgo.MessageCreate{Message: h.message("30", chat, "level up", me)})
	m := h.message("30", chat, "level up!", me)
	now := h.gw.Now()
	m.EditedTimestamp = &now
	h.gw.Send(&discordgo.MessageUpdate{Message: m})
	h.remove("30", chat)
	h.timers.expire()
	h.none()
	if len(h.store.rows) != 0 {
		t.Fatalf("rows %+v", h.store.rows)
	}

	h.gw.Send(&discordgo.MessageCreate{Message: h.message("31", chat, "beep", &discordgo.User{ID: "77", Bot: true})})
	if h.store.rows["31"].Content != "beep" {
		t.Fatalf("rows %+v", h.store.rows)
	}
}

func TestLongContentIsTruncated(t *testing.T) {
	h := newHarness(t)
	long := strings.Repeat("é", 5000)
	h.send("10", long)
	h.edit("10", long+"!")
	e := h.post()
	for _, name := range []string{"Before", "After"} {
		v := field(e, name)
		if utf8.RuneCountInString(v) != 1024 || !strings.HasSuffix(v, "…") {
			t.Fatalf("%s: %d runes", name, utf8.RuneCountInString(v))
		}
	}
	h.remove("10", chat)
	h.timers.expire()
	d := h.post().Description
	if utf8.RuneCountInString(d) != 4096 || !strings.HasSuffix(d, "…") {
		t.Fatalf("description %d runes", utf8.RuneCountInString(d))
	}
}

func TestLateCreateDoesNotOverwriteAnEdit(t *testing.T) {
	h := newHarness(t)
	h.edit("10", "hello")
	h.send("10", "helo")
	if got := h.store.rows["10"].Content; got != "hello" {
		t.Fatalf("content %q", got)
	}
}

func TestOlderEditHandledLateIsSkipped(t *testing.T) {
	h := newHarness(t)
	h.send("10", "one")
	older := h.message("10", chat, "two", user())
	then := h.gw.Now()
	older.EditedTimestamp = &then
	h.gw.Advance(time.Second)
	h.edit("10", "three")
	h.gw.Send(&discordgo.MessageUpdate{Message: older})
	if e := h.post(); field(e, "After") != "three" {
		t.Fatalf("got %s", dump([]*discordgo.MessageEmbed{e}))
	}
	if got := h.store.rows["10"].Content; got != "three" {
		t.Fatalf("content %q", got)
	}
}

func TestDeleteOvertakingItsCreateLeavesNothingCached(t *testing.T) {
	h := newHarness(t)
	h.remove("10", chat)
	h.send("10", "gone")
	if got := h.store.ids(); len(got) != 0 {
		t.Fatalf("cached %q", got)
	}
}

func TestBulkDeleteOvertakingACreateLeavesNothingCached(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.MessageDeleteBulk{GuildID: guildID, ChannelID: chat, Messages: []string{"10"}})
	h.timers.expire()
	h.posts()
	h.send("10", "gone")
	h.edit("10", "still gone")
	if got := h.store.ids(); len(got) != 0 {
		t.Fatalf("cached %q", got)
	}
}

// slowStore holds the first Save until released.
type slowStore struct {
	Store
	once             sync.Once
	entered, release chan struct{}
}

func (s *slowStore) Save(ctx context.Context, m Message) error {
	s.once.Do(func() {
		close(s.entered)
		<-s.release
	})
	return s.Store.Save(ctx, m)
}

func TestHandlersForOneMessageRunOneAtATime(t *testing.T) {
	h := newHarness(t)
	slow := &slowStore{Store: h.store, entered: make(chan struct{}), release: make(chan struct{})}
	h.m.store = slow
	var wg sync.WaitGroup
	wg.Go(func() { h.send("10", "rude") })
	<-slow.entered
	deleted := make(chan struct{})
	wg.Go(func() {
		defer close(deleted)
		h.remove("10", chat)
	})
	select {
	case <-deleted:
		t.Error("the delete ran while the create was still saving")
	case <-time.After(100 * time.Millisecond):
	}
	close(slow.release)
	wg.Wait()
	h.timers.expire()
	if d := h.post().Description; !strings.HasSuffix(d, "\nrude") {
		t.Fatalf("got %q", d)
	}
}

func (h *harness) attach(m *discordgo.Message, files ...string) *discordgo.Message {
	for _, f := range files {
		name, query, _ := strings.Cut(f, "?")
		m.Attachments = append(m.Attachments, &discordgo.MessageAttachment{
			Filename: name, URL: "https://cdn/" + name + "?" + query,
		})
	}
	return m
}

func (h *harness) editFiles(id, content string, files ...string) {
	m := h.attach(h.message(id, chat, content, user()), files...)
	now := h.gw.Now()
	m.EditedTimestamp = &now
	h.gw.Send(&discordgo.MessageUpdate{Message: m})
}

func TestRemovedAttachmentIsLogged(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.MessageCreate{Message: h.attach(h.message("10", chat, "look", user()), "a.png", "b.png", "b.png")})
	h.editFiles("10", "look", "a.png", "b.png")
	e := h.post()
	if got := field(e, "Removed attachments"); got != "b.png" || field(e, "Before") != "" {
		t.Fatalf("got %s", dump([]*discordgo.MessageEmbed{e}))
	}
	h.editFiles("10", "looked")
	e = h.post()
	if field(e, "Removed attachments") != "a.png\nb.png" || field(e, "After") != "looked" {
		t.Fatalf("got %s", dump([]*discordgo.MessageEmbed{e}))
	}
}

// Attachment URLs are signed and change without the files changing.
func TestRefreshedAttachmentURLsAreNotLogged(t *testing.T) {
	h := newHarness(t)
	h.gw.Send(&discordgo.MessageCreate{Message: h.attach(h.message("10", chat, "look", user()), "a.png?ex=1")})
	h.editFiles("10", "look", "a.png?ex=2")
	h.none()
	if got := h.store.rows["10"].Attachments[0].URL; got != "https://cdn/a.png?ex=2" {
		t.Fatalf("url %q", got)
	}
}

func TestFailedPostKeepsTheCachedMessage(t *testing.T) {
	h := newHarness(t)
	h.gw.Discord.Errs = map[string]error{"ChannelMessageSendComplex": errors.New("missing permissions")}
	h.send("10", "a")
	h.send("11", "b")
	h.remove("10", chat)
	h.gw.Send(&discordgo.MessageDeleteBulk{GuildID: guildID, ChannelID: chat, Messages: []string{"11"}})
	h.timers.expire()
	h.posts()
	if got := h.store.ids(); !slices.Equal(got, []string{"10", "11"}) {
		t.Fatalf("ids %q", got)
	}
}

func modDelete(channel string) *discordgo.GuildAuditLogEntryCreate {
	del := entry(discordgo.AuditLogActionMessageDelete, modID, userID)
	del.Options = &discordgo.AuditLogOptions{ChannelID: channel, Count: "1"}
	return del
}

func (h *harness) wantSelfDelete(id string) {
	h.t.Helper()
	h.check(h.post(), "noura", "**Message sent by <@"+userID+"> deleted in <#500>**\nmine", colorRed, id)
}

func TestSelfDeleteAfterAnUncachedModeratorDeleteIsNotCreditedToTheModerator(t *testing.T) {
	for name, entryFirst := range map[string]bool{"entry after": false, "entry before": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.send("10", "mine")
			if entryFirst {
				h.gw.Send(modDelete(chat))
			}
			h.remove("12", chat)
			h.post()
			h.remove("10", chat)
			if !entryFirst {
				h.gw.Send(modDelete(chat))
			}
			h.timers.expire()
			h.wantSelfDelete("10")
		})
	}
}

func TestUncachedModeratorDeleteAfterASelfDeleteDoesNotNameTheModerator(t *testing.T) {
	h := newHarness(t)
	h.send("10", "mine")
	h.remove("10", chat)
	h.remove("12", chat)
	h.post()
	h.gw.Send(modDelete(chat))
	h.wantSelfDelete("10")
}

func TestUncachedDeleteClaimsOnlyOneEntry(t *testing.T) {
	h := newHarness(t)
	h.remove("12", chat)
	h.post()
	h.gw.Send(modDelete(chat))
	h.send("10", "mine")
	h.remove("10", chat)
	h.gw.Send(modDelete(chat))
	h.check(h.post(), "noura", "**Message sent by <@"+userID+"> deleted in <#500>** by <@"+modID+">\nmine", colorRed, "10")
}

func (h *harness) thread(id, parent string, kind discordgo.ChannelType) {
	h.gw.Send(&discordgo.ThreadCreate{Channel: &discordgo.Channel{ID: id, GuildID: guildID, ParentID: parent, Type: kind}})
}

// logged reports whether a message sent, edited and deleted in the channel is
// cached and posted.
func (h *harness) logged(id, channel string) bool {
	h.t.Helper()
	h.gw.Send(&discordgo.MessageCreate{Message: h.message(id, channel, "x", user())})
	cached := len(h.store.rows) > 0
	m := h.message(id, channel, "y", user())
	now := h.gw.Now()
	m.EditedTimestamp = &now
	h.gw.Send(&discordgo.MessageUpdate{Message: m})
	h.remove(id, channel)
	h.timers.expire()
	posted := len(h.posts()) > 0
	if cached != posted {
		h.t.Errorf("channel %s: cached %v but posted %v", channel, cached, posted)
	}
	return posted
}

func TestPrivateChannelsAreNotLoggedUnlessOptedIn(t *testing.T) {
	h := newHarness(t)
	h.thread("910", chat, discordgo.ChannelTypeGuildPrivateThread)
	h.thread("911", secretCh, discordgo.ChannelTypeGuildPublicThread)
	h.thread("912", optInCh, discordgo.ChannelTypeGuildPublicThread)
	h.thread("913", optInCh, discordgo.ChannelTypeGuildPrivateThread)
	h.thread("914", "404", discordgo.ChannelTypeGuildPublicThread)
	for _, tc := range []struct {
		name, channel string
		want          bool
	}{
		{"public channel", chat, true},
		{"private thread", "910", false},
		{"@everyone denied", secretCh, false},
		{"thread of an @everyone-denied parent", "911", false},
		{"opted-in private channel", optInCh, true},
		{"thread of an opted-in channel", "912", true},
		{"private thread of an opted-in channel", "913", true},
		{"thread of an unknown parent", "914", false},
		{"unknown channel", "405", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := h.logged("20"+tc.channel, tc.channel); got != tc.want {
				t.Fatalf("logged %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIgnoredChannelBeatsOptIn(t *testing.T) {
	h := newHarnessWith(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"audit":{"channel_id":"900","ignored_channel_ids":["904"],"private_channel_ids":["904"]}}}}`})
	if h.logged("20", optInCh) {
		t.Fatal("an ignored channel was logged")
	}
}
