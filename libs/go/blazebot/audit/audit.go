// Package audit posts server events (members, roles, bans and messages) to a
// guild's log channel, naming who did it when the audit log says.
package audit

import (
	"context"
	"errors"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

const (
	section          = "audit"
	defaultRetention = 7
	queueSize        = 100
	purgeEvery       = time.Hour
	// callTimeout bounds work that happens after the event's context is gone.
	callTimeout = 10 * time.Second
	// drainTimeout bounds posting what is left at shutdown.
	drainTimeout = 5 * time.Second
)

type settings struct {
	ChannelID         string   `json:"channel_id"`
	IgnoredChannelIDs []string `json:"ignored_channel_ids"`
	PrivateChannelIDs []string `json:"private_channel_ids"`
	RetentionDays     int      `json:"retention_days"`
}

type guild struct {
	settings
	queue chan logEntry
}

// logEntry is one post waiting to be sent.
type logEntry struct {
	embed *discordgo.MessageEmbed
	// forget lists cached messages to delete once the post has succeeded.
	forget []string
}

type module struct {
	d     bot.Deps
	store Store
	// after runs fn once d has passed and returns a function cancelling it.
	after func(d time.Duration, fn func()) (stop func())

	// guilds is filled by Init and only read afterwards.
	guilds map[string]*guild
	audits *correlator
	roles  roleCache
	own    recentIDs

	messages *keyLock
	deleted  tombstones

	drainTimeout time.Duration
	// stopMu orders queueing against stopped, so every entry is either posted
	// or counted as dropped.
	stopMu  sync.RWMutex
	stopped bool
	dropped atomic.Int64
}

// New returns the audit log module.
func New() bot.Module { return newModule() }

func newModule() *module {
	return &module{
		messages:     newKeyLock(),
		drainTimeout: drainTimeout,
		after: func(d time.Duration, fn func()) func() {
			t := time.AfterFunc(d, fn)
			return func() { t.Stop() }
		},
	}
}

func (*module) Name() string { return section }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	m.d = d
	m.guilds = map[string]*guild{}
	for _, id := range d.Guilds.IDs() {
		if !d.Cfg.GuildAllowed(id) {
			continue
		}
		cfg := settings{RetentionDays: defaultRetention}
		ok, err := d.Guilds.Section(id, section, &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if !ok {
			continue
		}
		if cfg.ChannelID == "" {
			d.Log.Warn("audit section has no channel_id; audit log is off", "guild", id)
			continue
		}
		if cfg.RetentionDays <= 0 {
			cfg.RetentionDays = defaultRetention
		}
		m.guilds[id] = &guild{settings: cfg, queue: make(chan logEntry, queueSize)}
	}
	if m.store == nil && d.DB != nil {
		m.store = sqlStore{db: d.DB}
	}
	if m.store == nil && len(m.guilds) > 0 {
		return errors.New("the audit log needs a database")
	}
	m.audits = newCorrelator(d.Now, m.after, func(v any) { m.panicked("correlation", v) })

	m.registerMembers(r)
	m.registerRoles(r)
	m.registerMessages(r)
	bot.On(r, func(_ context.Context, e *discordgo.GuildAuditLogEntryCreate) {
		if m.guilds[e.GuildID] != nil && e.AuditLogEntry != nil && e.ActionType != nil {
			m.audits.observe(e.GuildID, e.AuditLogEntry)
		}
	})
	return nil
}

// send queues an embed without blocking the event handler on Discord.
func (m *module) send(guildID string, embed *discordgo.MessageEmbed, forget ...string) {
	m.stopMu.RLock()
	defer m.stopMu.RUnlock()
	if m.stopped {
		m.d.Log.Warn("shutting down; log entry dropped", "guild", guildID)
		return
	}
	select {
	case m.guilds[guildID].queue <- logEntry{embed: embed, forget: forget}:
	default:
		m.d.Log.Warn("log queue full; entry dropped", "guild", guildID)
	}
}

func (m *module) panicked(where string, v any) {
	m.d.Log.Error("panic", "in", where, "panic", v, "stack", string(debug.Stack()))
}

// deliver posts one entry. The cached messages it reports are kept until the
// post succeeds, so a failure does not lose the only copy.
func (m *module) deliver(ctx context.Context, channelID string, e logEntry) {
	defer func() {
		if v := recover(); v != nil {
			m.panicked("sender", v)
		}
	}()
	postCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := m.d.Discord.ChannelMessageSendComplex(channelID, &discordgo.MessageSend{
		Embeds:          []*discordgo.MessageEmbed{e.embed},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, discordgo.WithContext(postCtx))
	if err != nil {
		// A done ctx means the shutdown deadline cut the post off.
		if ctx.Err() != nil {
			m.dropped.Add(1)
		}
		m.d.Log.Error("post log entry", "channel", channelID, "error", err)
		return
	}
	if len(e.forget) > 0 {
		m.forget(ctx, e.forget...)
	}
}

// drain posts everything queued so far.
func (m *module) drain(ctx context.Context) {
	for _, g := range m.guilds {
		m.drainGuild(ctx, g)
	}
}

func (m *module) drainGuild(ctx context.Context, g *guild) {
	for ctx.Err() == nil {
		select {
		case e := <-g.queue:
			m.deliver(ctx, g.ChannelID, e)
		default:
			return
		}
	}
}

// Run sends each guild's queue in order and purges expired messages. On
// shutdown it posts what is held or queued, for at most drainTimeout, and
// nothing it started is still running once it returns.
func (m *module) Run(ctx context.Context) error {
	if m.store == nil {
		return nil
	}
	// A post in flight must survive ctx being cancelled.
	sendCtx, abandon := context.WithCancel(context.WithoutCancel(ctx))
	defer abandon()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for _, g := range m.guilds {
		wg.Go(func() {
			for {
				select {
				case e := <-g.queue:
					m.deliver(sendCtx, g.ChannelID, e)
				case <-stop:
					m.drainGuild(sendCtx, g)
					return
				}
			}
		})
	}

	tick := time.NewTicker(purgeEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		m.purge(ctx)
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}

	// The gateway is still open here: events handled from now on are not held
	// for an audit entry.
	m.audits.close()
	deadline := time.AfterFunc(m.drainTimeout, abandon)
	defer deadline.Stop()
	close(stop)
	wg.Wait()
	m.stop()
	return nil
}

// stop refuses further entries and reports how many were never posted.
func (m *module) stop() {
	m.stopMu.Lock()
	defer m.stopMu.Unlock()
	m.stopped = true
	n := m.dropped.Load()
	for _, g := range m.guilds {
		n += int64(len(g.queue))
	}
	if n > 0 {
		m.d.Log.Warn("log entries dropped at shutdown", "count", n)
	}
}

func (m *module) purge(ctx context.Context) {
	longest := defaultRetention
	remove := func(guildID string, days int) {
		n, err := m.store.Purge(ctx, guildID, m.d.Now().AddDate(0, 0, -days))
		if err != nil {
			if ctx.Err() == nil {
				m.d.Log.Error("purge message cache", "guild", guildID, "error", err)
			}
			return
		}
		if n > 0 {
			m.d.Log.Info("purged cached messages", "guild", guildID, "count", n)
		}
	}
	for id, g := range m.guilds {
		longest = max(longest, g.RetentionDays)
		remove(id, g.RetentionDays)
	}
	// Rows of a guild no longer configured must not stay forever.
	remove("", longest)
}

// ignores reports whether messages in the channel go uncached and unlogged.
// Anything the log channel's readers may not see is ignored unless opted in, and
// so is anything whose visibility is unknown.
func (g *guild) ignores(state *discordgo.State, channelID string) bool {
	skip := func(id string) bool { return id == g.ChannelID || slices.Contains(g.IgnoredChannelIDs, id) }
	if skip(channelID) {
		return true
	}
	c, ok := lookup(state, channelID)
	if !ok {
		return true
	}
	// A thread inherits its parent channel's exclusion.
	if c.thread && skip(c.parentID) {
		return true
	}
	if slices.Contains(g.PrivateChannelIDs, channelID) || c.thread && slices.Contains(g.PrivateChannelIDs, c.parentID) {
		return false
	}
	if c.private {
		return true
	}
	if !c.thread {
		return false
	}
	// A thread has no overwrites of its own.
	parent, ok := lookup(state, c.parentID)
	return !ok || parent.private
}

// channelAccess is what ignores needs to know of a channel.
type channelAccess struct {
	thread, private bool
	parentID        string
}

func lookup(state *discordgo.State, channelID string) (channelAccess, bool) {
	c, err := state.Channel(channelID)
	if err != nil {
		return channelAccess{}, false
	}
	state.RLock()
	defer state.RUnlock()
	out := channelAccess{
		thread:   c.IsThread(),
		parentID: c.ParentID,
		private:  c.Type == discordgo.ChannelTypeGuildPrivateThread,
	}
	for _, o := range c.PermissionOverwrites {
		// The @everyone role has the guild's ID.
		if o.Type == discordgo.PermissionOverwriteTypeRole && o.ID == c.GuildID && o.Deny&discordgo.PermissionViewChannel != 0 {
			out.private = true
		}
	}
	return out, true
}

func (m *module) selfID() string {
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	if m.d.State.User == nil {
		return ""
	}
	return m.d.State.User.ID
}
