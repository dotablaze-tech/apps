// Package live gives members the configured role while their presence shows
// them streaming, and takes it away when it no longer does. The role is
// entirely the bot's: hand edits are reverted.
package live

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

const (
	reconcileInterval = 5 * time.Minute
	// refusedCooldown spares Discord a retry on every presence update when it
	// refuses a change for good, such as for a role above the bot's own.
	refusedCooldown = 10 * time.Minute
)

type memberKey struct{ guildID, userID string }

// tracked is what is known of a member beyond the state cache.
type tracked struct {
	// busy marks a role change in flight. There is one at a time per member,
	// and it checks again when done, so everyone else can leave it to that.
	busy bool
	// changed is a role change Discord has not echoed back yet, during which
	// the cached member is out of date.
	changed *bool
	// described counts Discord's own descriptions of the member, so that a
	// call can tell one arrived while it was out.
	described int
	refused   bool
	retryAt   time.Time
}

type module struct {
	d        bot.Deps
	interval time.Duration
	// roles maps each configured, allowed guild to its Live role.
	roles map[string]string
	// vetted holds guilds whose role was last seen safe to manage, under mu.
	// Until GuildCreate has checked it, a role is not managed: handlers run on
	// goroutines of their own, so a presence can be handled first.
	vetted map[string]bool

	// mu guards members. It is never held across a REST call, which may sit
	// out a rate limit and would stall every other member behind it.
	mu      sync.Mutex
	members map[memberKey]*tracked
}

// New returns the Live role module. It reads the "live" guild config section.
func New() bot.Module {
	return &module{interval: reconcileInterval, roles: map[string]string{}, vetted: map[string]bool{}, members: map[memberKey]*tracked{}}
}

func (*module) Name() string { return "live" }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	m.d = d
	for _, guildID := range d.Guilds.IDs() {
		if !d.Cfg.GuildAllowed(guildID) {
			continue
		}
		var cfg struct {
			RoleID string `json:"role_id"`
		}
		ok, err := d.Guilds.Section(guildID, "live", &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if !ok || cfg.RoleID == "" {
			continue
		}
		if cfg.RoleID == guildID {
			d.Log.Error("Live role is @everyone; the Live role is off for this guild", "guild", guildID)
			continue
		}
		m.roles[guildID] = cfg.RoleID
	}

	bot.On(r, func(ctx context.Context, e *discordgo.PresenceUpdate) {
		if e.User != nil {
			m.sync(ctx, e.GuildID, e.User.ID)
		}
	})
	bot.On(r, m.guildCreate)
	bot.On(r, m.roleUpdate)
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
	bot.On(r, func(_ context.Context, e *discordgo.GuildMemberRemove) { m.left(e.Member) })
	return nil
}

// Run reconciles on every interval, so that a change Discord failed to make
// does not wait for the member's next event.
func (m *module) Run(ctx context.Context) error {
	if len(m.roles) == 0 {
		return nil
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		for _, guildID := range slices.Sorted(maps.Keys(m.roles)) {
			m.reconcile(ctx, guildID)
		}
	}
}

// guildCreate corrects roles that went stale while the bot was not listening.
func (m *module) guildCreate(ctx context.Context, e *discordgo.GuildCreate) {
	if roleID, ok := m.roles[e.ID]; ok && !m.vet(e.ID, roleID, e.Roles) {
		return
	}

	m.mu.Lock()
	for key, t := range m.members {
		if key.guildID == e.ID {
			t.changed = nil
			t.described++
		}
	}
	m.mu.Unlock()

	m.reconcile(ctx, e.ID)
}

// vet records whether the guild's Live role is safe to manage, given roles
// that include it, and reports the result.
func (m *module) vet(guildID, roleID string, roles []*discordgo.Role) bool {
	reason := unsafeRole(roles, roleID)
	m.mu.Lock()
	m.vetted[guildID] = reason == ""
	m.mu.Unlock()
	if reason != "" {
		m.d.Log.Error("Live role is not safe to manage; the Live role is off for this guild",
			"guild", guildID, "role", roleID, "reason", reason)
	}
	return reason == ""
}

// roleUpdate checks the Live role again when it is edited, so a permission
// added while the bot runs stops it at once.
func (m *module) roleUpdate(ctx context.Context, e *discordgo.GuildRoleUpdate) {
	roleID, ok := m.roles[e.GuildID]
	if !ok || e.Role == nil || e.Role.ID != roleID {
		return
	}
	m.mu.Lock()
	was := m.vetted[e.GuildID]
	m.mu.Unlock()
	if m.vet(e.GuildID, roleID, []*discordgo.Role{e.Role}) && !was {
		m.d.Log.Info("Live role is safe to manage again", "guild", e.GuildID, "role", roleID)
		m.reconcile(ctx, e.GuildID)
	}
}

// unsafeRole says why the bot must not strip roleID from members. A role that
// the guild does not list is left to Discord to refuse.
func unsafeRole(roles []*discordgo.Role, roleID string) string {
	for _, r := range roles {
		if r.ID != roleID {
			continue
		}
		switch {
		case r.Managed:
			return "role is managed by an integration or bot"
		case r.Permissions != 0:
			return "role grants permissions"
		}
	}
	return ""
}

// roleFor returns the Live role of the guild, if the module manages one.
func (m *module) roleFor(guildID string) (string, bool) {
	roleID, ok := m.roles[guildID]
	m.mu.Lock()
	defer m.mu.Unlock()
	return roleID, ok && m.vetted[guildID]
}

// reconcile syncs every cached member of the guild.
func (m *module) reconcile(ctx context.Context, guildID string) {
	if _, ok := m.roleFor(guildID); !ok {
		return
	}
	guild, err := m.d.State.Guild(guildID)
	if err != nil {
		return
	}
	m.d.State.RLock()
	userIDs := make([]string, 0, len(guild.Members))
	for _, member := range guild.Members {
		userIDs = append(userIDs, member.User.ID)
	}
	m.d.State.RUnlock()

	for _, userID := range userIDs {
		m.sync(ctx, guildID, userID)
	}
}

// refresh trusts a member Discord just described over what we last did, and
// corrects it if need be.
func (m *module) refresh(ctx context.Context, member *discordgo.Member) {
	if member == nil || member.User == nil {
		return
	}
	key := memberKey{member.GuildID, member.User.ID}
	m.mu.Lock()
	if t := m.members[key]; t != nil {
		t.changed = nil
		t.described++
	}
	m.mu.Unlock()
	m.sync(ctx, key.guildID, key.userID)
}

// left drops what was known of a member, so that rejoining starts afresh.
func (m *module) left(member *discordgo.Member) {
	if member == nil || member.User == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.members[memberKey{member.GuildID, member.User.ID}]; t != nil {
		*t = tracked{busy: t.busy, described: t.described + 1}
	}
}

// sync makes the member's Live role match their current presence.
func (m *module) sync(ctx context.Context, guildID, userID string) {
	roleID, ok := m.roleFor(guildID)
	if !ok {
		return
	}
	key := memberKey{guildID, userID}
	for ctx.Err() == nil {
		t, add, described, ok := m.claim(key, roleID)
		if !ok {
			return
		}
		change := m.d.Discord.GuildMemberRoleRemove
		if add {
			change = m.d.Discord.GuildMemberRoleAdd
		}
		err := change(guildID, userID, roleID, discordgo.WithContext(ctx))
		if !m.settle(key, t, add, described, err) {
			return
		}
	}
}

// claim reports the change the member needs, if any, and marks it in flight.
func (m *module) claim(key memberKey, roleID string) (t *tracked, add bool, described int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t = m.members[key]
	if t != nil && (t.busy || m.d.Now().Before(t.retryAt)) {
		return nil, false, 0, false
	}
	isBot, roles, known := m.member(key.guildID, key.userID)
	if !known || isBot {
		return nil, false, 0, false
	}
	add = m.streaming(key.guildID, key.userID)
	has := slices.Contains(roles, roleID)
	if t != nil && t.changed != nil {
		has = *t.changed
	}
	if has == add {
		return nil, false, 0, false
	}
	if t == nil {
		t = &tracked{}
		m.members[key] = t
	}
	t.busy = true
	return t, add, t.described, true
}

// settle records how a change went and reports whether to check the member
// again, since their presence may have moved on during the call.
func (m *module) settle(key memberKey, t *tracked, add bool, described int, err error) (again bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t.busy = false
	// A description that arrived during the call is newer than its outcome.
	current := t.described == described
	if err == nil {
		t.refused = false
		if current {
			t.changed = &add
		}
		return true
	}
	log := m.d.Log.With("guild", key.guildID, "user", key.userID, "add", add, "error", err)
	if !refused(err) {
		log.Error("change Live role")
		return false
	}
	if current {
		if !t.refused {
			log.Error("Discord refused the Live role change; retrying only occasionally", "cooldown", refusedCooldown)
		}
		t.refused = true
		t.retryAt = m.d.Now().Add(refusedCooldown)
	}
	return false
}

// refused reports an answer that repeating the request will not change.
func refused(err error) bool {
	var rest *discordgo.RESTError
	if !errors.As(err, &rest) || rest.Response == nil {
		return false
	}
	switch rest.Response.StatusCode {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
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
