// Package audit posts server events (members, roles, bans and messages) to a
// guild's log channel, naming who did it when the audit log says.
package audit

import (
	"context"
	"errors"
	"slices"
	"sync"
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
)

type settings struct {
	ChannelID         string   `json:"channel_id"`
	IgnoredChannelIDs []string `json:"ignored_channel_ids"`
	RetentionDays     int      `json:"retention_days"`
}

type guild struct {
	settings
	queue chan *discordgo.MessageEmbed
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
}

// New returns the audit log module.
func New() bot.Module { return newModule() }

func newModule() *module {
	return &module{
		messages: newKeyLock(),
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
		m.guilds[id] = &guild{settings: cfg, queue: make(chan *discordgo.MessageEmbed, queueSize)}
	}
	if m.store == nil && d.DB != nil {
		m.store = sqlStore{db: d.DB}
	}
	if m.store == nil && len(m.guilds) > 0 {
		return errors.New("the audit log needs a database")
	}
	m.audits = newCorrelator(d.Now, m.after)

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
func (m *module) send(guildID string, embed *discordgo.MessageEmbed) {
	select {
	case m.guilds[guildID].queue <- embed:
	default:
		m.d.Log.Warn("log queue full; entry dropped", "guild", guildID)
	}
}

func (m *module) post(ctx context.Context, channelID string, embed *discordgo.MessageEmbed) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := m.d.Discord.ChannelMessageSendComplex(channelID, &discordgo.MessageSend{
		Embeds:          []*discordgo.MessageEmbed{embed},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, discordgo.WithContext(ctx))
	if err != nil {
		m.d.Log.Error("post log entry", "channel", channelID, "error", err)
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
		case embed := <-g.queue:
			m.post(ctx, g.ChannelID, embed)
		default:
			return
		}
	}
}

// Run sends each guild's queue in order and purges expired messages. On
// shutdown it posts what is still held or queued.
func (m *module) Run(ctx context.Context) error {
	if m.store == nil {
		return nil
	}
	// A post in flight must survive ctx being cancelled.
	sendCtx := context.WithoutCancel(ctx)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for _, g := range m.guilds {
		wg.Go(func() {
			for {
				select {
				case embed := <-g.queue:
					m.post(sendCtx, g.ChannelID, embed)
				case <-stop:
					final, cancel := context.WithTimeout(sendCtx, callTimeout)
					defer cancel()
					m.drainGuild(final, g)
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
	m.audits.flush()
	close(stop)
	wg.Wait()
	return nil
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

func (g *guild) ignores(state *discordgo.State, channelID string) bool {
	skip := func(id string) bool { return id == g.ChannelID || slices.Contains(g.IgnoredChannelIDs, id) }
	if skip(channelID) {
		return true
	}
	// A thread inherits its parent channel's exclusion.
	c, err := state.Channel(channelID)
	if err != nil {
		return false
	}
	state.RLock()
	defer state.RUnlock()
	return c.IsThread() && skip(c.ParentID)
}

func (m *module) selfID() string {
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	if m.d.State.User == nil {
		return ""
	}
	return m.d.State.User.ID
}
