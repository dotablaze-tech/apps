package levels

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

const (
	section = "levels"

	// MEE6's rates, so progress carries on at the pace members are used to.
	minAward = 15
	maxAward = 25
	cooldown = time.Minute

	defaultMessage = "GG {user}, you just advanced to level {level}!"
)

type tier struct {
	Level  int    `json:"level"`
	RoleID string `json:"role_id"`
	// Name only picks the tier's emblem.
	Name string `json:"name"`
}

type settings struct {
	LevelupChannelID   string   `json:"levelup_channel_id"`
	ExcludedChannelIDs []string `json:"excluded_channel_ids"`
	BotChannelIDs      []string `json:"bot_channel_ids"`
	Tiers              []tier   `json:"tiers"`
	StackTiers         bool     `json:"stack_tiers"`
	// Shadow counts XP but posts nothing and changes no roles, so the module
	// can run beside the bot it replaces.
	Shadow         bool   `json:"shadow"`
	LevelupMessage string `json:"levelup_message"`
}

// Options replaces the module's dependencies in tests. The zero value uses the
// database and a real random source.
type Options struct {
	Store Store
	// IntN returns a number in [0, n).
	IntN func(n int) int
}

type module struct {
	opts Options
	d    bot.Deps
	// cfgs holds each configured guild's settings, decoded once by Init.
	cfgs map[string]settings

	// Backfills outlive the guild event that starts them; these track them so
	// shutdown can wait before the database closes. mu guards the other two.
	backfills sync.WaitGroup
	mu        sync.Mutex
	stopping  bool
	// A reconnect can announce a guild again before the last pass over it has
	// finished.
	running map[string]bool
}

var _ bot.Runner = (*module)(nil)

// New returns the levels module.
func New() bot.Module { return NewWith(Options{}) }

// NewWith returns the levels module with the given dependencies.
func NewWith(o Options) bot.Module { return &module{opts: o, running: map[string]bool{}} }

func (*module) Name() string { return section }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	if m.opts.Store == nil {
		if d.DB == nil {
			return errors.New("levels needs a database")
		}
		m.opts.Store = NewSQLStore(d.DB)
	}
	if m.opts.IntN == nil {
		m.opts.IntN = rand.IntN
	}
	m.d = d
	m.cfgs = map[string]settings{}
	for _, id := range d.Guilds.IDs() {
		if id == "" || !d.Cfg.GuildAllowed(id) {
			continue
		}
		cfg := settings{LevelupMessage: defaultMessage}
		ok, err := d.Guilds.Section(id, section, &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if ok {
			m.cfgs[id] = cfg
		}
	}
	bot.On(r, m.onMessage)
	bot.On(r, m.onGuildCreate)
	m.commands(r)
	return nil
}

func (m *module) settings(guildID string) (settings, bool) {
	cfg, ok := m.cfgs[guildID]
	return cfg, ok
}

func (m *module) onMessage(ctx context.Context, e *discordgo.MessageCreate) {
	if e.Message == nil || e.GuildID == "" || e.Author == nil || e.Author.Bot || e.WebhookID != "" {
		return
	}
	// Join, boost and pin notices carry the member as author but are not chat.
	if e.Type != discordgo.MessageTypeDefault && e.Type != discordgo.MessageTypeReply {
		return
	}
	cfg, ok := m.settings(e.GuildID)
	if !ok || m.excluded(cfg, e.ChannelID) {
		return
	}

	award := int64(minAward + m.opts.IntN(maxAward-minAward+1))
	total, awarded, err := m.opts.Store.Award(ctx, e.GuildID, e.Author.ID, award, m.d.Now(), cooldown)
	if err != nil {
		m.d.Log.Error("award xp", "guild", e.GuildID, "user", e.Author.ID, "error", err)
		return
	}
	if !awarded {
		return
	}
	level, _, _ := progress(total)
	before, _, _ := progress(total - award)
	if level == before {
		return
	}
	m.levelUp(ctx, cfg, e, before, level)
}

// excluded also covers threads under an excluded channel.
func (m *module) excluded(cfg settings, channelID string) bool {
	if slices.Contains(cfg.ExcludedChannelIDs, channelID) {
		return true
	}
	ch, err := m.d.State.Channel(channelID)
	if err != nil {
		return false
	}
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	return ch.IsThread() && slices.Contains(cfg.ExcludedChannelIDs, ch.ParentID)
}

func (m *module) levelUp(ctx context.Context, cfg settings, e *discordgo.MessageCreate, before, level int) {
	userID := e.Author.ID
	if cfg.Shadow {
		m.d.Log.Info("shadow: level up not announced", "guild", e.GuildID, "user", userID, "level", level)
	} else if cfg.LevelupChannelID != "" {
		content := strings.NewReplacer("{user}", "<@"+userID+">", "{level}", strconv.Itoa(level)).Replace(cfg.LevelupMessage)
		msg := &discordgo.MessageSend{
			Content:         content,
			AllowedMentions: &discordgo.MessageAllowedMentions{Users: []string{userID}},
		}
		if t, ok := topTier(cfg.Tiers, level); ok && t.Level > before {
			if file, url, ok := emblem(t.Name); ok {
				msg.Files = []*discordgo.File{file}
				msg.Embeds = []*discordgo.MessageEmbed{{
					Title:     t.Name + " tier",
					Color:     tierColour,
					Thumbnail: &discordgo.MessageEmbedThumbnail{URL: url},
				}}
			}
		}
		_, err := m.d.Discord.ChannelMessageSendComplex(cfg.LevelupChannelID, msg, discordgo.WithContext(ctx))
		// Uploading needs a permission the text does not, and art must not cost
		// the announcement. A 403 means nothing was posted.
		var rest *discordgo.RESTError
		if len(msg.Files) > 0 && errors.As(err, &rest) && rest.Response != nil && rest.Response.StatusCode == http.StatusForbidden {
			m.d.Log.Warn("level up refused with the emblem; sending without it", "guild", e.GuildID, "error", err)
			msg.Files, msg.Embeds[0].Thumbnail = nil, nil
			_, err = m.d.Discord.ChannelMessageSendComplex(cfg.LevelupChannelID, msg, discordgo.WithContext(ctx))
		}
		if err != nil {
			m.d.Log.Error("announce level up", "guild", e.GuildID, "user", userID, "error", err)
		}
	}

	if len(cfg.Tiers) == 0 {
		return
	}
	var held []string
	if e.Member != nil {
		held = e.Member.Roles
	} else if roles, ok := m.roles(ctx, e.GuildID, userID); ok {
		held = roles
	} else {
		return
	}
	m.applyTiers(ctx, cfg, e.GuildID, userID, level, held)
}

// Run implements bot.Runner. The module has no loop of its own; this waits for
// backfills to stop once the bot is shutting down.
func (m *module) Run(ctx context.Context) error {
	<-ctx.Done()
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	m.backfills.Wait()
	return nil
}

// onGuildCreate starts a backfill in the background: handlers of one event run
// in turn, and a pass over a whole guild would hold up the ones after it.
func (m *module) onGuildCreate(ctx context.Context, e *discordgo.GuildCreate) {
	if e.Guild == nil || e.Unavailable || !m.d.Cfg.GuildAllowed(e.ID) {
		return
	}
	cfg, ok := m.settings(e.ID)
	if !ok || len(cfg.Tiers) == 0 {
		return
	}
	guildID := e.ID
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.running[guildID] {
		return
	}
	m.running[guildID] = true
	m.backfills.Go(func() {
		defer func() {
			// The router's recovery does not reach this goroutine.
			if v := recover(); v != nil {
				m.d.Log.Error("backfill panic", "guild", guildID, "panic", v, "stack", string(debug.Stack()))
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.running, guildID)
		}()
		m.backfill(ctx, cfg, guildID)
	})
}

// backfill grants the tier roles members have earned but do not hold, such as
// after an import or while the bot was offline.
func (m *module) backfill(ctx context.Context, cfg settings, guildID string) {
	members, err := m.opts.Store.Members(ctx, guildID)
	if err != nil {
		m.d.Log.Error("backfill tier roles", "guild", guildID, "error", err)
		return
	}
	// One member at a time keeps the role requests within Discord's limits.
	for _, member := range members {
		if ctx.Err() != nil {
			return
		}
		level, _, _ := progress(member.XP)
		if len(earned(cfg.Tiers, level)) == 0 {
			continue
		}
		held, ok := m.roles(ctx, guildID, member.UserID)
		if !ok {
			continue
		}
		// The list ages while the pass runs; a level from it could restore a
		// tier that a level-up has since replaced.
		xp, err := m.opts.Store.XP(ctx, guildID, member.UserID)
		if err != nil {
			m.d.Log.Error("backfill tier roles", "guild", guildID, "user", member.UserID, "error", err)
			continue
		}
		level, _, _ = progress(xp)
		m.applyTiers(ctx, cfg, guildID, member.UserID, level, held)
	}
}

// roles returns the roles a member holds; ok is false when they are not in the
// guild or cannot be read.
func (m *module) roles(ctx context.Context, guildID, userID string) (roles []string, ok bool) {
	if member, err := m.d.State.Member(guildID, userID); err == nil {
		m.d.State.RLock()
		// Presence updates cache members with neither join date nor roles.
		complete := !member.JoinedAt.IsZero()
		roles = slices.Clone(member.Roles)
		m.d.State.RUnlock()
		if complete {
			return roles, true
		}
	}
	member, err := m.d.Discord.GuildMember(guildID, userID, discordgo.WithContext(ctx))
	if err != nil {
		var rest *discordgo.RESTError
		if errors.As(err, &rest) && rest.Message != nil && rest.Message.Code == discordgo.ErrCodeUnknownMember {
			return nil, false
		}
		m.d.Log.Warn("read member roles", "guild", guildID, "user", userID, "error", err)
		return nil, false
	}
	return member.Roles, true
}
