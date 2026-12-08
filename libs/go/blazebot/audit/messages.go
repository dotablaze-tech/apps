package audit

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

// freshEdit separates a real edit from an old edited message Discord resends,
// for instance when it is pinned.
const freshEdit = time.Minute

const notCached = "*not cached*"

// recentIDs remembers the latest messages blazebot sent. They are never stored,
// and a delete event names no author to recognise them by.
type recentIDs struct {
	mu    sync.Mutex
	set   map[string]bool
	order []string
}

const recentLimit = 1000

func (r *recentIDs) add(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.set == nil {
		r.set = map[string]bool{}
	}
	r.set[id] = true
	r.order = append(r.order, id)
	if len(r.order) > recentLimit {
		delete(r.set, r.order[0])
		r.order = r.order[1:]
	}
}

func (r *recentIDs) has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.set[id]
}

func (m *module) registerMessages(r *bot.Router) {
	bot.On(r, m.messageCreate)
	bot.On(r, m.messageUpdate)
	bot.On(r, m.messageDelete)
	bot.On(r, m.messageDeleteBulk)
}

// watched reports whether messages in the channel are logged.
func (m *module) watched(guildID, channelID string) bool {
	return len(m.logsFor(guildID, channelID)) > 0
}

func cached(msg *discordgo.Message) Message {
	out := Message{
		ID: msg.ID, GuildID: msg.GuildID, ChannelID: msg.ChannelID, AuthorID: msg.Author.ID,
		Content: msg.Content, CreatedAt: msg.Timestamp, EditedAt: msg.EditedTimestamp,
	}
	for _, a := range msg.Attachments {
		out.Attachments = append(out.Attachments, Attachment{Filename: a.Filename, URL: a.URL})
	}
	return out
}

// storeContext lets a handler finish its store calls during shutdown, when the
// event's context is already cancelled.
func storeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
}

func (m *module) save(ctx context.Context, msg Message) {
	ctx, cancel := storeContext(ctx)
	defer cancel()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = m.d.Now()
	}
	if err := m.store.Save(ctx, msg); err != nil {
		m.d.Log.Error("cache message", "message", msg.ID, "error", err)
	}
}

func (m *module) lookup(ctx context.Context, id string) (Message, bool) {
	ctx, cancel := storeContext(ctx)
	defer cancel()
	msg, ok, err := m.store.Get(ctx, id)
	if err != nil {
		m.d.Log.Error("read cached message", "message", id, "error", err)
		return Message{}, false
	}
	return msg, ok
}

func (m *module) forget(ctx context.Context, ids ...string) {
	ctx, cancel := storeContext(ctx)
	defer cancel()
	if err := m.store.Delete(ctx, ids...); err != nil {
		m.d.Log.Error("drop cached messages", "error", err)
	}
}

func (m *module) messageCreate(ctx context.Context, e *discordgo.MessageCreate) {
	if e.Author == nil || !m.watched(e.GuildID, e.ChannelID) {
		return
	}
	if e.Author.ID == m.selfID() {
		m.own.add(e.ID)
		return
	}
	defer m.messages.lock(e.ID)()
	if m.deleted.has(e.ID, m.d.Now()) {
		return
	}
	m.save(ctx, cached(e.Message))
}

// messageAuthor is as much of the author as is known from their ID.
func (m *module) messageAuthor(guildID, userID string) discordgo.User {
	member, err := m.d.State.Member(guildID, userID)
	if err != nil {
		return discordgo.User{ID: userID}
	}
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	return *member.User
}

// messageEmbed is headed by the author and identified by the message.
func (m *module) messageEmbed(heading string, u discordgo.User, messageID string, color int, description string) *discordgo.MessageEmbed {
	e := m.embed(color, messageID, description)
	if u.Username == "" {
		e.Author = author(heading, "")
	} else {
		e.Author = author(u.String(), u.AvatarURL("128"))
	}
	return e
}

func (m *module) messageUpdate(ctx context.Context, e *discordgo.MessageUpdate) {
	// Link previews and other server-side updates have no author or edit time.
	if e.Author == nil || e.EditedTimestamp == nil {
		return
	}
	to := m.logsFor(e.GuildID, e.ChannelID)
	if len(to) == 0 {
		return
	}
	if e.Author.ID == m.selfID() {
		return
	}
	next := cached(e.Message)
	defer m.messages.lock(e.ID)()
	// A delete handled first has already dropped, or will drop, the copy.
	save := func() {
		if !m.deleted.has(e.ID, m.d.Now()) {
			m.save(ctx, next)
		}
	}
	before := notCached
	var removed []string
	contentChanged := true
	if old, ok := m.lookup(ctx, e.ID); ok {
		// A newer edit was handled first.
		if old.EditedAt != nil && e.EditedTimestamp.Before(*old.EditedAt) {
			return
		}
		next.CreatedAt = old.CreatedAt
		removed = removedFiles(old.Attachments, next.Attachments)
		contentChanged = old.Content != next.Content
		if !contentChanged && len(removed) == 0 {
			if !slices.Equal(old.Attachments, next.Attachments) {
				save()
			}
			return
		}
		before = orElse(old.Content, "*empty*")
	} else if m.d.Now().Sub(*e.EditedTimestamp) > freshEdit {
		return
	}
	save()

	u := m.userOf(e.Author)
	embed := m.messageEmbed("Message Edited", u, e.ID, colorOrange, fmt.Sprintf(
		"**Message edited in %s** [Jump to message](https://discord.com/channels/%s/%s/%s)",
		channelMention(e.ChannelID), e.GuildID, e.ChannelID, e.ID))
	if contentChanged {
		addField(embed, "Before", before)
		addField(embed, "After", orElse(next.Content, "*empty*"))
	}
	if len(removed) > 0 {
		addField(embed, "Removed attachments", strings.Join(removed, "\n"))
	}
	m.send(e.GuildID, to, embed)
}

// removedFiles names the attachments of old that now lacks. It compares names
// because the URLs are signed and change on their own.
func removedFiles(old, now []Attachment) []string {
	left := map[string]int{}
	for _, a := range now {
		left[a.Filename]++
	}
	var out []string
	for _, a := range old {
		if left[a.Filename] > 0 {
			left[a.Filename]--
			continue
		}
		out = append(out, a.Filename)
	}
	return out
}

// entomb marks a message deleted and returns what was cached of it.
func (m *module) entomb(ctx context.Context, id string) (Message, bool) {
	defer m.messages.lock(id)()
	m.deleted.add(id, m.d.Now())
	return m.lookup(ctx, id)
}

func (m *module) messageDelete(ctx context.Context, e *discordgo.MessageDelete) {
	// Chosen now: the channel may change visibility, or go, while the post
	// waits for its audit entry.
	to := m.logsFor(e.GuildID, e.ChannelID)
	if len(to) == 0 || m.own.has(e.ID) {
		return
	}
	guildID, channelID, id := e.GuildID, e.ChannelID, e.ID
	old, ok := m.entomb(ctx, id)
	if !ok {
		// Without an author there is no waiting for its audit entry, but the
		// entry still arrives and must not be credited to another delete.
		m.audits.claim(guildID, channelID)
		m.send(guildID, to, m.messageEmbed("Message Deleted", discordgo.User{}, id, colorRed, fmt.Sprintf(
			"**Message deleted in %s**\nThe message was not cached, so its author and content are unknown.",
			channelMention(channelID))))
		return
	}

	embed := m.messageEmbed("Message Deleted", m.messageAuthor(guildID, old.AuthorID), id, colorRed, "")
	if len(old.Attachments) > 0 {
		names := make([]string, len(old.Attachments))
		for i, a := range old.Attachments {
			names[i] = a.Filename
		}
		addField(embed, "Attachments", strings.Join(names, "\n"))
	}
	// Only a deletion by someone other than the author is in the audit log.
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMessageDelete, old.AuthorID}, &waiter{
		accepts: func(entry *discordgo.AuditLogEntry) bool {
			return entry.Options != nil && entry.Options.ChannelID == channelID
		},
		done: func(entry *discordgo.AuditLogEntry) {
			embed.Description = truncate(fmt.Sprintf("**Message sent by %s deleted in %s**%s\n%s",
				mention(old.AuthorID), channelMention(channelID), by(entry), old.Content), maxDescription)
			m.send(guildID, to, embed, id)
		},
	})
}

func (m *module) messageDeleteBulk(_ context.Context, e *discordgo.MessageDeleteBulk) {
	to := m.logsFor(e.GuildID, e.ChannelID)
	if len(to) == 0 {
		return
	}
	guildID, ids := e.GuildID, slices.Clone(e.Messages)
	for _, id := range ids {
		unlock := m.messages.lock(id)
		m.deleted.add(id, m.d.Now())
		unlock()
	}
	embed := m.serverEmbed(guildID, "Bulk Message Delete", e.ChannelID, colorRed, "")
	count := fmt.Sprintf("**%d messages deleted in %s**", len(ids), channelMention(e.ChannelID))
	m.audits.await(auditKey{guildID, discordgo.AuditLogActionMessageBulkDelete, e.ChannelID}, &waiter{
		done: func(entry *discordgo.AuditLogEntry) {
			embed.Description = count + by(entry)
			m.send(guildID, to, embed, ids...)
		},
	})
}
