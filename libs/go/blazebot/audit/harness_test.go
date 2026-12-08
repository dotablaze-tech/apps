package audit

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
)

const (
	guildID   = "1"
	logCh     = "900"
	ignoredCh = "901"
	boardCh   = "902"
	chat      = "500"
	secretCh  = "903"
	optInCh   = "904"
	selfID    = "999"
	liveRole  = "700"
	modRole   = "701"
	userID    = "175928847299117063"
	modID     = "42"
)

const guildsJSON = `{"guilds":{"1":{"audit":{"channel_id":"900","ignored_channel_ids":["901"],"private_channel_ids":["904"]}}}}`

type fakeTimer struct {
	d       time.Duration
	fn      func()
	stopped bool
}

type fakeTimers struct {
	mu  sync.Mutex
	all []*fakeTimer
}

func (f *fakeTimers) after(d time.Duration, fn func()) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{d: d, fn: fn}
	f.all = append(f.all, t)
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		t.stopped = true
	}
}

// expire runs every timer that was not stopped, as if the window had passed.
func (f *fakeTimers) expire() {
	f.mu.Lock()
	due := f.all
	f.all = nil
	f.mu.Unlock()
	for _, t := range due {
		if !t.stopped {
			t.fn()
		}
	}
}

type fakeStore struct {
	mu   sync.Mutex
	rows map[string]Message
}

func (s *fakeStore) Save(ctx context.Context, m Message) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.rows[m.ID]; ok && old.EditedAt != nil && (m.EditedAt == nil || m.EditedAt.Before(*old.EditedAt)) {
		return nil
	}
	s.rows[m.ID] = m
	return nil
}

func (s *fakeStore) Get(ctx context.Context, id string) (Message, bool, error) {
	if ctx.Err() != nil {
		return Message{}, false, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.rows[id]
	return m, ok, nil
}

func (s *fakeStore) Delete(ctx context.Context, ids ...string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		delete(s.rows, id)
	}
	return nil
}

func (s *fakeStore) Purge(_ context.Context, guild string, before time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for id, m := range s.rows {
		if (guild == "" || m.GuildID == guild) && m.CreatedAt.Before(before) {
			delete(s.rows, id)
			n++
		}
	}
	return n, nil
}

func (s *fakeStore) ids() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.rows {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

type harness struct {
	t      *testing.T
	gw     *bottest.Gateway
	m      *module
	timers *fakeTimers
	store  *fakeStore
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, bottest.Options{GuildsJSON: guildsJSON})
}

func newHarnessWith(t *testing.T, o bottest.Options) *harness {
	t.Helper()
	h := &harness{t: t, timers: &fakeTimers{}, store: &fakeStore{rows: map[string]Message{}}}
	h.m = newModule()
	h.m.store = h.store
	h.m.after = h.timers.after
	h.gw = bottest.NewGatewayWith(t, o, h.m)
	h.gw.Deps.State.User = &discordgo.User{ID: selfID}
	h.gw.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{
		ID:   guildID,
		Name: "Blazes",
		Icon: "icon",
		Channels: []*discordgo.Channel{
			{ID: chat, GuildID: guildID, Type: discordgo.ChannelTypeGuildText},
			{ID: ignoredCh, GuildID: guildID, Type: discordgo.ChannelTypeGuildText},
			{ID: logCh, GuildID: guildID, Type: discordgo.ChannelTypeGuildText},
			{ID: secretCh, GuildID: guildID, Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: hidden(guildID)},
			{ID: optInCh, GuildID: guildID, Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: hidden(guildID)},
			{ID: boardCh, GuildID: guildID, Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: hidden(guildID)},
		},
		Roles: []*discordgo.Role{
			{ID: guildID, Name: "@everyone"},
			{ID: liveRole, Name: "Live", Color: 0xff0000},
			{ID: modRole, Name: "Mod", Permissions: discordgo.PermissionKickMembers},
		},
		Members: []*discordgo.Member{{
			User:     &discordgo.User{ID: userID, Username: "noura", Discriminator: "0"},
			JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			Roles:    []string{modRole},
		}},
	}})
	return h
}

func user() *discordgo.User {
	return &discordgo.User{ID: userID, Username: "noura", Discriminator: "0"}
}

// sent sends what is queued and returns the embeds posted since the last
// call, by channel.
func (h *harness) sent() map[string][]*discordgo.MessageEmbed {
	h.t.Helper()
	h.m.drain(h.t.Context())
	out := map[string][]*discordgo.MessageEmbed{}
	for _, c := range h.gw.Discord.CallsTo("ChannelMessageSendComplex") {
		msg := c.Args[1].(*discordgo.MessageSend)
		if msg.AllowedMentions == nil || len(msg.AllowedMentions.Parse) != 0 {
			h.t.Fatal("log posts must not ping")
		}
		ch := c.Args[0].(string)
		out[ch] = append(out[ch], msg.Embeds...)
	}
	h.gw.Discord.Reset()
	return out
}

// posts is sent for a guild with the one log channel.
func (h *harness) posts() []*discordgo.MessageEmbed {
	h.t.Helper()
	got := h.sent()
	for ch := range got {
		if ch != logCh {
			h.t.Fatalf("posted to %v", ch)
		}
	}
	return got[logCh]
}

func (h *harness) post() *discordgo.MessageEmbed {
	h.t.Helper()
	got := h.posts()
	if len(got) != 1 {
		h.t.Fatalf("want one embed, got %d: %s", len(got), dump(got))
	}
	return got[0]
}

func (h *harness) none() {
	h.t.Helper()
	if got := h.posts(); len(got) != 0 {
		h.t.Fatalf("want no embeds, got %s", dump(got))
	}
}

func dump(embeds []*discordgo.MessageEmbed) string {
	var b strings.Builder
	for _, e := range embeds {
		b.WriteString("[" + heading(e) + " | " + e.Description)
		for _, f := range e.Fields {
			b.WriteString(" | " + f.Name + "=" + f.Value)
		}
		b.WriteString("]")
	}
	return b.String()
}

func heading(e *discordgo.MessageEmbed) string {
	var parts []string
	if e.Author != nil {
		parts = append(parts, e.Author.Name)
	}
	if e.Title != "" {
		parts = append(parts, e.Title)
	}
	return strings.Join(parts, " / ")
}

func field(e *discordgo.MessageEmbed, name string) string {
	for _, f := range e.Fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

func (h *harness) check(e *discordgo.MessageEmbed, wantHeading, wantDesc string, color int, id string) {
	h.t.Helper()
	if heading(e) != wantHeading || e.Description != wantDesc || e.Color != color {
		h.t.Fatalf("got %q %q %#x\nwant %q %q %#x", heading(e), e.Description, e.Color, wantHeading, wantDesc, color)
	}
	if e.Footer == nil || e.Footer.Text != "ID: "+id {
		h.t.Fatalf("footer %+v, want ID %s", e.Footer, id)
	}
	if e.Timestamp != h.gw.Now().Format(time.RFC3339) {
		h.t.Fatalf("timestamp %q", e.Timestamp)
	}
}

func entry(action discordgo.AuditLogAction, executor, target string, changes ...*discordgo.AuditLogChange) *discordgo.GuildAuditLogEntryCreate {
	return &discordgo.GuildAuditLogEntryCreate{
		GuildID: guildID,
		AuditLogEntry: &discordgo.AuditLogEntry{
			ID: "e", ActionType: &action, UserID: executor, TargetID: target, Changes: changes,
		},
	}
}

func change(key discordgo.AuditLogChangeKey, oldValue, newValue any) *discordgo.AuditLogChange {
	return &discordgo.AuditLogChange{Key: &key, OldValue: oldValue, NewValue: newValue}
}

func roleChange(key discordgo.AuditLogChangeKey, id, name string) *discordgo.AuditLogChange {
	return change(key, nil, []any{map[string]any{"id": id, "name": name}})
}

func memberUpdate(nick string, roles ...string) *discordgo.GuildMemberUpdate {
	return &discordgo.GuildMemberUpdate{Member: &discordgo.Member{
		GuildID: guildID, User: user(), Nick: nick, Roles: roles,
		JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
}

// hidden is an overwrite denying View Channel to the role.
func hidden(roleID string) []*discordgo.PermissionOverwrite {
	return []*discordgo.PermissionOverwrite{{
		ID: roleID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel,
	}}
}
