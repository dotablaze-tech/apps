package main

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	channelCooldown = 30 * time.Second
	viewerCooldown  = 60 * time.Second
	maxMessageAge   = 30 * time.Second
	// Twitch allows a normal account one message per second in a channel and 20
	// per 30s, counted across every app and instance using it. These cap this
	// instance only, which cannot see the others, so they guarantee neither: the
	// account should be a VIP or moderator, which spares it the hour-long mute.
	replyGap    = 2 * time.Second
	replyWindow = 30 * time.Second
	replyMost   = 4
	// Only command messages are remembered, so this is far more than can
	// arrive within maxMessageAge without tripping the age check.
	rememberedIDs = 1024
	// Twitch says to give up on a clip it has not served after 60s; half of
	// that keeps a stuck clip from holding the single slot past the cooldown.
	clipBudget  = 30 * time.Second
	replyBudget = 10 * time.Second
)

var viewerLogin = regexp.MustCompile(`^[A-Za-z0-9_]{1,25}$`)

type chatEvent struct {
	ChatterID    string `json:"chatter_user_id"`
	ChatterLogin string `json:"chatter_user_login"`
	MessageID    string `json:"message_id"`
	Message      struct {
		Text string `json:"text"`
	} `json:"message"`
	Badges              []badge `json:"badges"`
	SourceBroadcasterID string  `json:"source_broadcaster_user_id"`
}

type badge struct {
	SetID string `json:"set_id"`
}

type chatAPI interface {
	createClip(ctx context.Context) (string, error)
	sendChat(ctx context.Context, text, replyTo string) error
}

// bot decides what to do with chat messages. handle must be called from one
// goroutine at a time and never blocks, so the socket keeps being served.
type bot struct {
	command         string
	broadcasterOnly bool
	broadcaster     string
	botID           string
	api             chatAPI
	cooldown        *limiter
	seen            *recentIDs
	now             func() time.Time
	log             *slog.Logger
	replies         outbox

	off     atomic.Bool
	busy    atomic.Bool
	pending sync.WaitGroup
}

func newBot(cfg settings, api chatAPI, log *slog.Logger) *bot {
	return &bot{
		command:         cfg.command,
		broadcasterOnly: cfg.broadcasterOnly,
		broadcaster:     cfg.broadcaster,
		botID:           cfg.botID,
		replies:         outbox{gap: replyGap, window: replyWindow, most: replyMost},
		api:             api,
		cooldown:        newLimiter(channelCooldown, viewerCooldown),
		seen:            newRecentIDs(rememberedIDs),
		now:             time.Now,
		log:             log,
	}
}

// handle acts on one chat message. Chat text is matched and then dropped: it
// is never logged or repeated back into chat.
func (b *bot) handle(ctx context.Context, sentAt time.Time, ev chatEvent) {
	// Other things post as the bot account too; none of it is a command.
	if ev.ChatterID == b.botID {
		return
	}
	words := slices.DeleteFunc(strings.Fields(ev.Message.Text), invisible)
	if len(words) == 0 || !strings.EqualFold(words[0], b.command) {
		return
	}
	if b.now().Sub(sentAt) > maxMessageAge {
		return
	}
	if ev.MessageID == "" || !b.seen.add(ev.MessageID) {
		return
	}
	// A shared chat session delivers the other channels' messages here too.
	if ev.SourceBroadcasterID != "" && ev.SourceBroadcasterID != b.broadcaster {
		return
	}
	// Only the bare pair toggles: "!clip off the wall play" asks for a clip.
	if len(words) == 2 {
		switch strings.ToLower(words[1]) {
		case "off":
			b.toggle(ctx, ev, true, "Clipping is off.")
			return
		case "on":
			b.toggle(ctx, ev, false, "Clipping is on.")
			return
		}
	}
	if b.off.Load() || (b.broadcasterOnly && ev.ChatterID != b.broadcaster) {
		return
	}
	// Checked before the cooldown so a refused request does not use it up.
	if b.busy.Load() || !b.cooldown.allow(ev.ChatterID) {
		return
	}
	b.busy.Store(true)
	b.pending.Go(func() { b.clip(ctx, ev) })
}

// invisible reports a word with nothing to see. Some chat clients append one to
// get a repeated message past Twitch's duplicate filter.
func invisible(word string) bool {
	return !strings.ContainsFunc(word, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
}

func (b *bot) toggle(ctx context.Context, ev chatEvent, off bool, confirmation string) {
	if !b.mayToggle(ev) {
		return
	}
	// Confirming only a change keeps a repeated command from filling chat.
	if b.off.Swap(off) == off {
		return
	}
	b.log.Info("clipping toggled", "off", off)
	b.reply(ctx, confirmation, ev.MessageID)
}

func (b *bot) mayToggle(ev chatEvent) bool {
	if ev.ChatterID == b.broadcaster {
		return true
	}
	// Lead moderators show their own badge in place of the moderator one.
	return slices.ContainsFunc(ev.Badges, func(b badge) bool {
		return b.SetID == "moderator" || b.SetID == "lead_moderator"
	})
}

func (b *bot) clip(ctx context.Context, ev chatEvent) {
	defer b.busy.Store(false)
	login := ev.ChatterLogin
	if !viewerLogin.MatchString(login) {
		login = "a viewer"
	}
	clipCtx, cancel := context.WithTimeout(ctx, clipBudget)
	defer cancel()
	link, err := b.api.createClip(clipCtx)
	var text string
	switch {
	case err == nil:
		b.log.Info("clip created", "user", login, "link", link)
		text = "Clip by " + login + ": " + link
	case errors.Is(err, errOffline):
		text = "Can't clip: the stream is offline."
	case errors.Is(err, errClipsBlocked):
		// Twitch uses one status for several causes, so chat is not told which.
		b.log.Warn("clip refused", "user", login, "error", err)
		text = "Can't clip: this channel's clip settings don't allow it."
	default:
		b.log.Error("clip failed", "user", login, "error", err)
		text = "Clip failed, try again in a moment."
	}
	// Turned off while the clip was being made: stay silent.
	if b.off.Load() {
		return
	}
	b.reply(ctx, text, ev.MessageID)
}

// reply claims a send slot at once, keeping replies in order, and sends when it
// comes up. With no slot left the reply is skipped.
func (b *bot) reply(ctx context.Context, text, replyTo string) {
	wait, ok := b.replies.reserve(b.now())
	if !ok {
		b.log.Warn("chat reply skipped: this instance's reply budget is used up")
		return
	}
	b.pending.Go(func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		ctx, cancel := context.WithTimeout(ctx, replyBudget)
		defer cancel()
		if err := b.api.sendChat(ctx, text, replyTo); err != nil {
			b.log.Error("chat reply not sent", "error", err)
		}
	})
}

// outbox allows most sends per window, at least gap apart.
type outbox struct {
	mu          sync.Mutex
	gap, window time.Duration
	most        int
	slots       []time.Time
}

// reserve claims the next send time and returns how long to wait for it.
func (o *outbox) reserve(now time.Time) (time.Duration, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.slots = slices.DeleteFunc(o.slots, func(t time.Time) bool { return now.Sub(t) >= o.window })
	if len(o.slots) >= o.most {
		return 0, false
	}
	at := now
	if n := len(o.slots); n > 0 && at.Before(o.slots[n-1].Add(o.gap)) {
		at = o.slots[n-1].Add(o.gap)
	}
	o.slots = append(o.slots, at)
	return at.Sub(now), true
}

// recentIDs remembers the last n ids, because Twitch delivers at least once.
type recentIDs struct {
	ids  map[string]struct{}
	ring []string
	next int
}

func newRecentIDs(n int) *recentIDs {
	return &recentIDs{ids: make(map[string]struct{}, n), ring: make([]string, n)}
}

// add records id and reports whether it was new.
func (r *recentIDs) add(id string) bool {
	if _, ok := r.ids[id]; ok {
		return false
	}
	delete(r.ids, r.ring[r.next])
	r.ring[r.next] = id
	r.ids[id] = struct{}{}
	r.next = (r.next + 1) % len(r.ring)
	return true
}
