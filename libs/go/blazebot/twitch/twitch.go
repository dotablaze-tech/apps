// Package twitch posts a go-live alert when a tracked Twitch channel starts
// streaming. It polls the Helix API and remembers the last stream announced,
// so each stream is posted once per guild.
package twitch

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

const (
	styleFull    = "full"
	styleCompact = "compact"

	pollInterval = time.Minute
	// A stream that returns under a new ID inside this window is the same
	// session: a weak mobile signal drops the stream and Twitch restarts it.
	resumeWindow = 15 * time.Minute
	// lastSeenEvery is how stale the stored last-seen time may get while a
	// stream stays live, so a live stream costs a write every few minutes
	// rather than every poll. The resume window is then 10 to 15 minutes.
	lastSeenEvery  = 5 * time.Minute
	requestTimeout = 10 * time.Second
)

// Anything else makes Helix reject the whole request, every channel included.
var validLogin = regexp.MustCompile(`^[a-z0-9_]{1,25}$`)

type subscription struct {
	guildID string

	Login      string `json:"login"`
	ChannelID  string `json:"channel_id"`
	PingRoleID string `json:"ping_role_id"`
	// Style is full (the default) or compact.
	Style string `json:"style"`
}

type module struct {
	tokenURL string
	apiURL   string
	interval time.Duration
	store    stateStore

	d      bot.Deps
	helix  *helix
	subs   []subscription
	logins []string
	// unsaved holds records the store refused, so that a database that cannot
	// be written does not mean a new post on every poll.
	unsaved map[[2]string]record
	// notFound holds logins already warned about, so the warning is not
	// repeated every time the hourly re-check fails.
	notFound map[string]bool
}

// New returns the Twitch alerts module. It reads the "twitch" guild config
// section and polls only when both Twitch credentials are set.
func New() bot.Module {
	return &module{
		tokenURL: defaultTokenURL,
		apiURL:   defaultAPIURL,
		interval: pollInterval,
		unsaved:  map[[2]string]record{},
		notFound: map[string]bool{},
	}
}

func (*module) Name() string { return "twitch" }

func (m *module) Init(_ *bot.Router, d bot.Deps) error {
	m.d = d
	if !d.Cfg.TwitchEnabled() {
		d.Log.Warn("Twitch credentials are not set; go-live alerts are off")
		return nil
	}
	m.subs = subscriptions(d)
	if len(m.subs) == 0 {
		return nil
	}
	if m.store == nil {
		if d.DB == nil {
			return errors.New("twitch alerts need a database")
		}
		m.store = sqlStore{d.DB}
	}
	for _, s := range m.subs {
		m.logins = append(m.logins, s.Login)
	}
	slices.Sort(m.logins)
	m.logins = slices.Compact(m.logins)
	m.helix = newHelix(d.Cfg.TwitchClientID, d.Cfg.TwitchClientSecret,
		&http.Client{Timeout: requestTimeout}, m.tokenURL, m.apiURL, d.Now)
	return nil
}

// subscriptions reads the usable subscriptions of every allowed guild.
func subscriptions(d bot.Deps) []subscription {
	var subs []subscription
	seen := map[[2]string]bool{}
	for _, guildID := range d.Guilds.IDs() {
		if !d.Cfg.GuildAllowed(guildID) {
			continue
		}
		var cfg struct {
			Subscriptions []subscription `json:"subscriptions"`
		}
		ok, err := d.Guilds.Section(guildID, "twitch", &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if !ok {
			continue
		}
		for _, s := range cfg.Subscriptions {
			s.guildID = guildID
			s.Login = strings.ToLower(s.Login)
			if s.Style == "" {
				s.Style = styleFull
			}
			var problem string
			switch {
			case !validLogin.MatchString(s.Login):
				problem = "login is not a Twitch login"
			case s.ChannelID == "":
				problem = "channel_id is missing"
			case s.Style != styleFull && s.Style != styleCompact:
				problem = "style must be full or compact"
			case seen[[2]string{guildID, s.Login}]:
				problem = "login is listed twice"
			}
			if problem != "" {
				d.Log.Error("skipping Twitch subscription", "guild", guildID, "login", s.Login, "reason", problem)
				continue
			}
			if s.Style == styleCompact && s.PingRoleID != "" {
				d.Log.Warn("ping_role_id is ignored by the compact style", "guild", guildID, "login", s.Login)
			}
			seen[[2]string{guildID, s.Login}] = true
			subs = append(subs, s)
		}
	}
	return subs
}

// Run polls at once and then on every interval.
func (m *module) Run(ctx context.Context) error {
	if m.helix == nil {
		return nil
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		m.poll(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *module) poll(ctx context.Context) {
	if len(m.logins) == 0 {
		return
	}
	live, err := m.helix.streams(ctx, m.logins)
	if err != nil {
		// Nothing is known, so no state changes.
		if ctx.Err() == nil {
			m.d.Log.Warn("poll Twitch", "error", err)
		}
		return
	}
	for _, sub := range m.subs {
		if ctx.Err() != nil {
			return
		}
		u, err := m.helix.user(ctx, sub.Login)
		if errors.Is(err, errUserNotFound) {
			if !m.notFound[sub.Login] {
				m.notFound[sub.Login] = true
				m.d.Log.Warn("Twitch does not know this login; checking again hourly", "login", sub.Login)
			}
			continue
		}
		if err != nil {
			m.d.Log.Warn("look up Twitch user", "login", sub.Login, "error", err)
			continue
		}
		delete(m.notFound, sub.Login)
		s, isLive := live[sub.Login]
		m.update(ctx, sub, u, s, isLive)
	}
}

// update moves one subscription to what this poll saw, posting when a stream
// not yet announced appears.
func (m *module) update(ctx context.Context, sub subscription, u user, s stream, isLive bool) {
	log := m.d.Log.With("guild", sub.guildID, "login", sub.Login)
	key := [2]string{sub.guildID, u.ID}
	prev, dirty := m.unsaved[key]
	if !dirty {
		var err error
		if prev, err = m.store.Get(ctx, sub.guildID, u.ID); err != nil {
			log.Error("stream state", "error", err)
			return
		}
	}

	now := m.d.Now()
	next := prev
	switch {
	case !isLive:
		next.Live = false
	case s.ID == prev.StreamID:
		next.Live, next.Login = true, sub.Login
		if now.Sub(prev.LastSeen) >= lastSeenEvery {
			next.LastSeen = now
		}
	case prev.StreamID != "" && now.Sub(prev.LastSeen) < resumeWindow:
		next.Live, next.Login, next.LastSeen, next.StreamID = true, sub.Login, now, s.ID
		if !prev.Live {
			log.Info("stream resumed; keeping the earlier alert", "stream", s.ID)
		}
	default:
		msg, err := m.post(ctx, sub, u, s)
		if err != nil {
			log.Error("post go-live alert", "channel", sub.ChannelID, "error", err)
			return
		}
		// Saved before anything else: until then a crash posts this again.
		m.save(ctx, log, sub.guildID, record{
			BroadcasterID: u.ID,
			Login:         sub.Login,
			Live:          true,
			StreamID:      s.ID,
			ChannelID:     sub.ChannelID,
			MessageID:     msg.ID,
			StartedAt:     s.StartedAt,
			LastSeen:      now,
		})
		log.Info("posted go-live alert", "stream", s.ID, "channel", sub.ChannelID)
		return
	}
	if next != prev || dirty {
		m.save(ctx, log, sub.guildID, next)
	}
}

// save stores r, or holds it in memory for a later poll when the store fails.
func (m *module) save(ctx context.Context, log *slog.Logger, guildID string, r record) {
	// Shutdown must not lose the record of a post already made.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	key := [2]string{guildID, r.BroadcasterID}
	if err := m.store.Save(saveCtx, guildID, r); err != nil {
		m.unsaved[key] = r
		log.Error("stream state", "error", err)
		return
	}
	delete(m.unsaved, key)
}

func (m *module) post(ctx context.Context, sub subscription, u user, s stream) (*discordgo.Message, error) {
	// A send abandoned at shutdown may still arrive, and would then be posted
	// again on the next boot.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	send := alert(sub, s, u, m.d.Now())
	msg, err := m.d.Discord.ChannelMessageSendComplex(sub.ChannelID, send, discordgo.WithContext(sendCtx))
	// Uploading needs a permission the text does not, and art must not cost an
	// alert. A 403 means nothing was posted, so sending again cannot duplicate.
	var rest *discordgo.RESTError
	if len(send.Files) > 0 && errors.As(err, &rest) && rest.Response.StatusCode == http.StatusForbidden {
		m.d.Log.Warn("post refused with the banner; sending without it", "channel", sub.ChannelID, "error", err)
		send = alert(sub, s, u, m.d.Now())
		send.Files, send.Embeds[0].Image = nil, nil
		msg, err = m.d.Discord.ChannelMessageSendComplex(sub.ChannelID, send, discordgo.WithContext(sendCtx))
	}
	return msg, err
}
