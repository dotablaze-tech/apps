// Package live gives members the configured role while their presence shows
// them streaming, and takes it away when it no longer does. The role is
// entirely the bot's: hand edits are reverted.
package live

import (
	"context"
	"slices"
	"sync"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

type memberKey struct{ guildID, userID string }

type module struct {
	d bot.Deps
	// roles maps each configured guild to its Live role.
	roles map[string]string

	// mu serialises role changes: events arrive on separate goroutines, and
	// each one acts on the state as it is when its turn comes.
	mu sync.Mutex
	// changed records role changes Discord has not echoed back yet, during
	// which the cached member is out of date.
	changed map[memberKey]bool
}

// New returns the Live role module. It reads the "live" guild config section.
func New() bot.Module {
	return &module{roles: map[string]string{}, changed: map[memberKey]bool{}}
}

func (*module) Name() string { return "live" }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	m.d = d
	for _, guildID := range d.Guilds.IDs() {
		var cfg struct {
			RoleID string `json:"role_id"`
		}
		ok, err := d.Guilds.Section(guildID, "live", &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if ok && cfg.RoleID != "" {
			m.roles[guildID] = cfg.RoleID
		}
	}

	bot.On(r, func(ctx context.Context, e *discordgo.PresenceUpdate) {
		if e.User != nil {
			m.sync(ctx, e.GuildID, e.User.ID)
		}
	})
	bot.On(r, m.reconcile)
	// The full member list follows GuildCreate in chunks, and only it holds
	// the offline members of a large guild.
	bot.On(r, func(ctx context.Context, e *discordgo.GuildMembersChunk) {
		for _, member := range e.Members {
			if member.User != nil {
				m.sync(ctx, e.GuildID, member.User.ID)
			}
		}
	})
	bot.On(r, func(ctx context.Context, e *discordgo.GuildMemberAdd) { m.refresh(ctx, e.Member) })
	bot.On(r, func(ctx context.Context, e *discordgo.GuildMemberUpdate) { m.refresh(ctx, e.Member) })
	bot.On(r, func(_ context.Context, e *discordgo.GuildMemberRemove) { m.forget(e.Member) })
	return nil
}

// reconcile corrects roles that went stale while the bot was not listening.
func (m *module) reconcile(ctx context.Context, e *discordgo.GuildCreate) {
	if _, ok := m.roles[e.ID]; !ok {
		return
	}
	guild, err := m.d.State.Guild(e.ID)
	if err != nil {
		return
	}
	m.d.State.RLock()
	userIDs := make([]string, 0, len(guild.Members))
	for _, member := range guild.Members {
		userIDs = append(userIDs, member.User.ID)
	}
	m.d.State.RUnlock()

	m.mu.Lock()
	for key := range m.changed {
		if key.guildID == e.ID {
			delete(m.changed, key)
		}
	}
	m.mu.Unlock()

	for _, userID := range userIDs {
		m.sync(ctx, e.ID, userID)
	}
}

// refresh trusts a member Discord just described over what we last did, and
// corrects it if need be.
func (m *module) refresh(ctx context.Context, member *discordgo.Member) {
	if member == nil || member.User == nil {
		return
	}
	m.forget(member)
	m.sync(ctx, member.GuildID, member.User.ID)
}

func (m *module) forget(member *discordgo.Member) {
	if member == nil || member.User == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.changed, memberKey{member.GuildID, member.User.ID})
}

// sync makes the member's Live role match their current presence.
func (m *module) sync(ctx context.Context, guildID, userID string) {
	roleID, ok := m.roles[guildID]
	if !ok || ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	isBot, roles, ok := m.member(guildID, userID)
	if !ok || isBot {
		return
	}
	streaming := m.streaming(guildID, userID)
	key := memberKey{guildID, userID}
	has, pending := m.changed[key]
	if !pending {
		has = slices.Contains(roles, roleID)
	}
	if has == streaming {
		return
	}

	change := m.d.Discord.GuildMemberRoleRemove
	if streaming {
		change = m.d.Discord.GuildMemberRoleAdd
	}
	if err := change(guildID, userID, roleID, discordgo.WithContext(ctx)); err != nil {
		m.d.Log.Error("change Live role", "guild", guildID, "user", userID, "add", streaming, "error", err)
		return
	}
	m.changed[key] = streaming
}

// member returns the member's bot flag and roles from the state cache. ok is
// false for the bare entry the cache builds from a presence update, which has
// neither: the member list or a member event fills it in.
func (m *module) member(guildID, userID string) (isBot bool, roles []string, ok bool) {
	cached, err := m.d.State.Member(guildID, userID)
	if err != nil {
		return false, nil, false
	}
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	if cached.JoinedAt.IsZero() || cached.User == nil {
		return false, nil, false
	}
	return cached.User.Bot, slices.Clone(cached.Roles), true
}

func (m *module) streaming(guildID, userID string) bool {
	guild, err := m.d.State.Guild(guildID)
	if err != nil {
		return false
	}
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	for _, p := range guild.Presences {
		if p.User.ID == userID {
			return slices.ContainsFunc(p.Activities, func(a *discordgo.Activity) bool {
				return a.Type == discordgo.ActivityTypeStreaming
			})
		}
	}
	return false
}
