// Package audit posts server events (members, roles, bans and messages) to a
// guild's log channels, naming who did it when the audit log says.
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

const (
	scopePublic = "public"
	scopeAll    = "all"
)

type output struct {
	ChannelID string `json:"channel_id"`
	Scope     string `json:"scope"`
}

type settings struct {
	// ChannelID is shorthand for one public output.
	ChannelID         string   `json:"channel_id"`
	Outputs           []output `json:"outputs"`
	IgnoredChannelIDs []string `json:"ignored_channel_ids"`
	PrivateChannelIDs []string `json:"private_channel_ids"`
	RetentionDays     int      `json:"retention_days"`
}

// sink is one log channel. Each has its own queue, so a slow or failing
// channel cannot hold up another.
type sink struct {
	guildID, channelID string
	// all also shows private channels.
	all   bool
	queue chan logEntry
	// refused marks a full log already reported as unsafe.
	refused atomic.Bool
}

type guild struct {
	settings
	sinks []*sink
}

// logEntry is one post waiting to be sent.
type logEntry struct {
	embed  *discordgo.MessageEmbed
	forget *fanout
}

// fanout deletes cached messages once every log the entry went to has posted
// it. A failed or dropped post keeps them, so it does not lose the only copy.
type fanout struct {
	ids    []string
	left   atomic.Int32
	failed atomic.Bool
}

// done records one post's outcome and reports whether the copies can go now.
func (f *fanout) done(ok bool) bool {
	if !ok {
		f.failed.Store(true)
	}
	return f.left.Add(-1) == 0 && !f.failed.Load()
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
	bans     recentBans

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
		sinks := sinksOf(cfg, func(msg string, args ...any) { d.Log.Warn(msg, append([]any{"guild", id}, args...)...) })
		if len(sinks) == 0 {
			d.Log.Warn("audit section has no log channel; audit log is off", "guild", id)
			continue
		}
		if cfg.RetentionDays <= 0 {
			cfg.RetentionDays = defaultRetention
		}
		for _, s := range sinks {
			s.guildID = id
		}
		m.guilds[id] = &guild{settings: cfg, sinks: sinks}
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
	// Reports an unsafe full log at start rather than at its first post.
	bot.On(r, func(_ context.Context, e *discordgo.GuildCreate) {
		if e.Guild == nil || e.Unavailable || m.guilds[e.ID] == nil {
			return
		}
		for _, s := range m.guilds[e.ID].sinks {
			m.usable(s)
		}
	})
	bot.On(r, func(_ context.Context, e *discordgo.GuildAuditLogEntryCreate) {
		if m.guilds[e.GuildID] != nil && e.AuditLogEntry != nil && e.ActionType != nil {
			m.audits.observe(e.GuildID, e.AuditLogEntry)
		}
	})
	return nil
}

// sinksOf lists a guild's log channels, the legacy channel_id first. A scope
// it does not know is read as public, so a typo never widens what is shown.
func sinksOf(cfg settings, warn func(msg string, args ...any)) []*sink {
	outputs := cfg.Outputs
	if cfg.ChannelID != "" {
		outputs = append([]output{{ChannelID: cfg.ChannelID, Scope: scopePublic}}, outputs...)
	}
	var out []*sink
	for _, o := range outputs {
		if o.ChannelID == "" {
			warn("audit output has no channel_id; skipped")
			continue
		}
		if slices.ContainsFunc(out, func(s *sink) bool { return s.channelID == o.ChannelID }) {
			warn("audit output listed twice; the first is used", "channel", o.ChannelID)
			continue
		}
		switch o.Scope {
		case "", scopePublic, scopeAll:
		default:
			warn("unknown audit output scope; treated as public", "channel", o.ChannelID, "scope", o.Scope)
		}
		out = append(out, &sink{channelID: o.ChannelID, all: o.Scope == scopeAll, queue: make(chan logEntry, queueSize)})
	}
	return out
}

// send queues an embed on each log without blocking the event handler on
// Discord. The cached messages named by forget are deleted once every one of
// those posts has succeeded.
func (m *module) send(guildID string, to []*sink, embed *discordgo.MessageEmbed, forget ...string) {
	if len(to) == 0 {
		return
	}
	var f *fanout
	if len(forget) > 0 {
		f = &fanout{ids: forget}
		f.left.Store(int32(len(to)))
	}
	m.stopMu.RLock()
	defer m.stopMu.RUnlock()
	if m.stopped {
		m.d.Log.Warn("shutting down; log entry dropped", "guild", guildID)
		return
	}
	for _, s := range to {
		select {
		case s.queue <- logEntry{embed: embed, forget: f}:
		default:
			if f != nil {
				f.done(false)
			}
			m.d.Log.Warn("log queue full; entry dropped", "guild", guildID, "channel", s.channelID)
		}
	}
}

// everyLog lists all of a guild's logs, for events that belong to no channel.
func (m *module) everyLog(guildID string) []*sink {
	if g := m.guilds[guildID]; g != nil {
		return g.sinks
	}
	return nil
}

// logsFor lists the logs that show messages in the channel.
func (m *module) logsFor(guildID, channelID string) []*sink {
	if g := m.guilds[guildID]; g != nil {
		return g.logsFor(m.d.State, channelID)
	}
	return nil
}

func (m *module) panicked(where string, v any) {
	m.d.Log.Error("panic", "in", where, "panic", v, "stack", string(debug.Stack()))
}

// deliver posts one entry. A panic leaves its fanout unfinished, which keeps
// the cached copies.
func (m *module) deliver(ctx context.Context, s *sink, e logEntry) {
	defer func() {
		if v := recover(); v != nil {
			m.panicked("sender", v)
		}
	}()
	if !m.usable(s) {
		if e.forget != nil {
			e.forget.done(false)
		}
		return
	}
	postCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// The client writes Type on the embed it posts, and one embed is fanned out
	// to several logs, so each post gets its own copy.
	embed := *e.embed
	_, err := m.d.Discord.ChannelMessageSendComplex(s.channelID, &discordgo.MessageSend{
		Embeds:          []*discordgo.MessageEmbed{&embed},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, discordgo.WithContext(postCtx))
	if err != nil {
		// A done ctx means the shutdown deadline cut the post off.
		if ctx.Err() != nil {
			m.dropped.Add(1)
		}
		m.d.Log.Error("post log entry", "channel", s.channelID, "error", err)
		if e.forget != nil {
			e.forget.done(false)
		}
		return
	}
	if e.forget != nil && e.forget.done(true) {
		m.forget(ctx, e.forget.ids...)
	}
}

// drain posts everything queued so far.
func (m *module) drain(ctx context.Context) {
	for _, g := range m.guilds {
		for _, s := range g.sinks {
			m.drainSink(ctx, s)
		}
	}
}

func (m *module) drainSink(ctx context.Context, s *sink) {
	for ctx.Err() == nil {
		select {
		case e := <-s.queue:
			m.deliver(ctx, s, e)
		default:
			return
		}
	}
}

// Run sends each log's queue in order and purges expired messages. On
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
		for _, s := range g.sinks {
			wg.Go(func() {
				for {
					select {
					case e := <-s.queue:
						m.deliver(sendCtx, s, e)
					case <-stop:
						m.drainSink(sendCtx, s)
						return
					}
				}
			})
		}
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
		for _, s := range g.sinks {
			n += int64(len(s.queue))
		}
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

// logsFor lists the logs that show messages in the channel. A private channel
// shows only in full logs unless it is opted in. A log channel, an ignored
// channel and a channel whose visibility is unknown show in none.
func (g *guild) logsFor(state *discordgo.State, channelID string) []*sink {
	private, logged := g.visibility(state, channelID)
	switch {
	case !logged:
		return nil
	case !private:
		return g.sinks
	}
	var out []*sink
	for _, s := range g.sinks {
		if s.all {
			out = append(out, s)
		}
	}
	return out
}

// visibility reports whether the channel's messages are logged at all, and
// whether only full logs may show them.
func (g *guild) visibility(state *discordgo.State, channelID string) (private, logged bool) {
	skip := func(id string) bool {
		return slices.Contains(g.IgnoredChannelIDs, id) ||
			slices.ContainsFunc(g.sinks, func(s *sink) bool { return s.channelID == id })
	}
	if skip(channelID) {
		return false, false
	}
	c, ok := lookup(state, channelID)
	if !ok {
		return false, false
	}
	// A thread inherits its parent channel's exclusion.
	if c.thread && skip(c.parentID) {
		return false, false
	}
	if slices.Contains(g.PrivateChannelIDs, channelID) || c.thread && slices.Contains(g.PrivateChannelIDs, c.parentID) {
		return false, true
	}
	if c.private || !c.thread {
		return c.private, true
	}
	// A thread has no overwrites of its own.
	parent, ok := lookup(state, c.parentID)
	if !ok {
		return false, false
	}
	return parent.private, true
}

// channelAccess is what visibility needs to know of a channel.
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
