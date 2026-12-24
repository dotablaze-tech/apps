// Package promo posts a member's own Twitch stream in the configured channel
// when their Discord presence shows them going live.
package promo

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/levels"
)

const (
	section  = "promo"
	cooldown = 6 * time.Hour
	// resumeWindow is how long a presence may stop showing the stream and
	// still count as the same one. Restarting Discord or a dropped connection
	// clears a presence mid-stream.
	resumeWindow = 30 * time.Minute
	// maxTitle keeps a post short; Discord allows 2000 characters in all.
	maxTitle = 200
)

var (
	twitchHosts  = []string{"twitch.tv", "www.twitch.tv", "m.twitch.tv"}
	loginPattern = regexp.MustCompile(`^[a-z0-9_]{1,25}$`)
	guildOnly    = []discordgo.InteractionContextType{discordgo.InteractionContextGuild}
	markdown     = regexp.MustCompile("[\\\\*_`~|<>\\[\\]()#:./-]")
)

type settings struct {
	Enabled   bool   `json:"enabled"`
	ChannelID string `json:"channel_id"`
	MinLevel  int    `json:"min_level"`
}

// XPReader reads a member's total XP.
type XPReader interface {
	XP(ctx context.Context, guildID, userID string) (int64, error)
}

// Options holds the module's dependencies; unset ones use the database.
type Options struct {
	Store Store
	XP    XPReader
}

type memberKey struct{ guildID, userID string }

// session is what was last seen of a member's stream.
type session struct {
	live  bool
	ended time.Time
}

type module struct {
	opts Options
	d    bot.Deps
	cfgs map[string]settings

	mu       sync.Mutex
	sessions map[memberKey]*session
	// seeded holds guilds whose streams in progress are known. Handlers run on
	// goroutines of their own, so a presence can be handled before the guild,
	// when a stream that has run for hours would look new.
	seeded map[string]bool
}

// New returns the promo module. It reads the "promo" guild config section.
func New() bot.Module { return NewWith(Options{}) }

// NewWith returns the promo module with the given dependencies.
func NewWith(o Options) bot.Module {
	return &module{opts: o, cfgs: map[string]settings{}, sessions: map[memberKey]*session{}, seeded: map[string]bool{}}
}

func (*module) Name() string { return section }

func (m *module) Init(r *bot.Router, d bot.Deps) error {
	m.d = d
	for _, id := range d.Guilds.IDs() {
		if !d.Cfg.GuildAllowed(id) {
			continue
		}
		var cfg settings
		ok, err := d.Guilds.Section(id, section, &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
			continue
		}
		if !ok || !cfg.Enabled {
			continue
		}
		if cfg.ChannelID == "" || cfg.MinLevel < 1 {
			d.Log.Error("promo needs channel_id and a min_level of at least 1; it is off for this guild", "guild", id)
			continue
		}
		m.cfgs[id] = cfg
	}
	if len(m.cfgs) == 0 {
		return nil
	}

	if m.opts.Store == nil || m.opts.XP == nil {
		if d.DB == nil {
			return errors.New("promo needs a database")
		}
		if m.opts.Store == nil {
			m.opts.Store = NewSQLStore(d.DB)
		}
		if m.opts.XP == nil {
			m.opts.XP = levels.NewSQLStore(d.DB)
		}
	}
	bot.On(r, m.ready)
	bot.On(r, m.guildCreate)
	bot.On(r, m.presence)
	r.Command(&discordgo.ApplicationCommand{
		Name:        "promo",
		Description: "Choose whether your Twitch streams are shared here",
		Contexts:    &guildOnly,
		Options: []*discordgo.ApplicationCommandOption{
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "off", Description: "Stop sharing your streams"},
			{Type: discordgo.ApplicationCommandOptionSubCommand, Name: "on", Description: "Share your streams again"},
		},
	}, m.command)
	return nil
}

// guildCreate notes who is already live, so that a start or reconnect does not
// post streams that began earlier.
func (m *module) guildCreate(_ context.Context, e *discordgo.GuildCreate) {
	if _, ok := m.cfgs[e.ID]; !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	live := m.live(e.ID)
	for key, s := range m.sessions {
		if _, ok := live[key.userID]; key.guildID == e.ID && s.live && !ok {
			*s = session{ended: m.d.Now()}
		}
	}
	for userID := range live {
		m.sessions[memberKey{e.ID, userID}] = &session{live: true}
	}
	m.seeded[e.ID] = true
}

// ready marks the start of a new gateway connection, which begins with streams
// that started while there was none.
func (m *module) ready(context.Context, *discordgo.Ready) {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.seeded)
}

func (m *module) presence(ctx context.Context, e *discordgo.PresenceUpdate) {
	cfg, ok := m.cfgs[e.GuildID]
	if !ok || e.User == nil {
		return
	}
	// The state cache holds this same presence and rewrites it in place.
	m.d.State.RLock()
	userID := e.User.ID
	m.d.State.RUnlock()

	if s, ok := m.started(memberKey{e.GuildID, userID}); ok {
		m.post(ctx, cfg, e.GuildID, userID, s)
	}
}

// started records whether the member is live and returns their stream if it was
// not seen before. Each stream gets one chance, so a member who was not
// eligible when it began is not posted later in it.
func (m *module) started(key memberKey) (stream, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Events can be handled out of order, so what counts is the cache, read
	// under mu, and not the event.
	current, live := m.live(key.guildID)[key.userID]
	s := m.sessions[key]
	if !live {
		if s != nil && s.live {
			*s = session{ended: m.d.Now()}
		}
		return stream{}, false
	}
	seen := !m.seeded[key.guildID]
	if s != nil {
		seen = seen || s.live || m.d.Now().Sub(s.ended) < resumeWindow
	}
	m.sessions[key] = &session{live: true}
	return current, !seen
}

// live returns the guild's streams in progress by user ID.
func (m *module) live(guildID string) map[string]stream {
	guild, err := m.d.State.Guild(guildID)
	if err != nil {
		return nil
	}
	m.d.State.RLock()
	defer m.d.State.RUnlock()
	streams := map[string]stream{}
	for _, p := range guild.Presences {
		if s, ok := streaming(p); ok {
			streams[p.User.ID] = s
		}
	}
	return streams
}

func (m *module) post(ctx context.Context, cfg settings, guildID, userID string, s stream) {
	log := m.d.Log.With("guild", guildID, "user", userID)
	name, isBot, err := m.member(ctx, guildID, userID)
	if err != nil {
		log.Error("read member to promote", "error", err)
		return
	}
	if isBot {
		return
	}
	xp, err := m.opts.XP.XP(ctx, guildID, userID)
	if err != nil {
		log.Error("read level to promote", "error", err)
		return
	}
	if levels.LevelForXP(xp) < cfg.MinLevel {
		return
	}
	now := m.d.Now()
	claimed, err := m.opts.Store.Claim(ctx, guildID, userID, now)
	if err != nil {
		log.Error("claim promo post", "error", err)
		return
	}
	if !claimed {
		return
	}
	if _, err := m.d.Discord.ChannelMessageSendComplex(cfg.ChannelID, alert(name, s), discordgo.WithContext(ctx)); err != nil {
		log.Error("post promo", "channel", cfg.ChannelID, "error", err)
		// A shutdown that failed the post must not also cost them the next one.
		if err := m.opts.Store.Release(context.WithoutCancel(ctx), guildID, userID, now); err != nil {
			log.Error("release promo claim", "error", err)
		}
	}
}

// member returns the member's name and bot flag. A presence carries only the
// user's ID, and so does the cache entry built from one.
func (m *module) member(ctx context.Context, guildID, userID string) (name string, isBot bool, err error) {
	if cached, err := m.d.State.Member(guildID, userID); err == nil {
		m.d.State.RLock()
		complete := !cached.JoinedAt.IsZero() && cached.User != nil
		if complete {
			name, isBot = cached.DisplayName(), cached.User.Bot
		}
		m.d.State.RUnlock()
		if complete {
			return name, isBot, nil
		}
	}
	member, err := m.d.Discord.GuildMember(guildID, userID, discordgo.WithContext(ctx))
	if err != nil {
		return "", false, err
	}
	return member.DisplayName(), member.User.Bot, nil
}

func (m *module) command(ctx context.Context, i *discordgo.InteractionCreate) {
	if i.Member == nil || i.Member.User == nil {
		return
	}
	if _, ok := m.cfgs[i.GuildID]; !ok {
		m.reply(ctx, i, "Stream sharing is off in this server.")
		return
	}
	options := i.ApplicationCommandData().Options
	if len(options) != 1 {
		return
	}
	off := options[0].Name == "off"
	if err := m.opts.Store.SetOptOut(ctx, i.GuildID, i.Member.User.ID, off); err != nil {
		m.d.Log.Error("save promo preference", "guild", i.GuildID, "user", i.Member.User.ID, "error", err)
		m.reply(ctx, i, "That could not be saved. Please try again later.")
		return
	}
	if off {
		m.reply(ctx, i, "Your streams will not be shared here. `/promo on` turns it back on.")
		return
	}
	m.reply(ctx, i, "Your streams can be shared here again.")
}

func (m *module) reply(ctx context.Context, i *discordgo.InteractionCreate, content string) {
	err := m.d.Discord.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Content: content, Flags: discordgo.MessageFlagsEphemeral},
	}, discordgo.WithContext(ctx))
	if err != nil {
		m.d.Log.Error("answer /promo", "guild", i.GuildID, "error", err)
	}
}

type stream struct{ login, title string }

// streaming returns the Twitch stream a presence shows, if any.
func streaming(p *discordgo.Presence) (stream, bool) {
	if p == nil || p.User == nil {
		return stream{}, false
	}
	for _, a := range p.Activities {
		if a == nil || a.Type != discordgo.ActivityTypeStreaming {
			continue
		}
		if login, ok := twitchLogin(a.URL); ok {
			return stream{login: login, title: a.Details}, true
		}
	}
	return stream{}, false
}

// twitchLogin returns the channel a Twitch URL names. The URL is whatever the
// member's client sent, so posts use only the login taken from it.
func twitchLogin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !slices.Contains(twitchHosts, strings.ToLower(u.Host)) {
		return "", false
	}
	login := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/"), "/"))
	return login, loginPattern.MatchString(login)
}

// alert sends no embed, leaving Discord to preview the link.
func alert(name string, s stream) *discordgo.MessageSend {
	lines := []string{"🎥 " + plain(name) + " is now live on Twitch!"}
	if title := plain(s.title); title != "" {
		lines = append(lines, title)
	}
	lines = append(lines, "🔗 Watch here: https://www.twitch.tv/"+s.login)
	return &discordgo.MessageSend{
		Content:         strings.Join(lines, "\n"),
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
}

// plain makes free text from a member show as typed: one line, no formatting
// and no links beside the stream's own.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		// These could reverse how the rest of the post reads.
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxTitle {
		s = string(r[:maxTitle]) + "…"
	}
	return markdown.ReplaceAllString(s, `\$0`)
}
