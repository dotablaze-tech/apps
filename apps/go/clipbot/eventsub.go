package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const eventSubURL = "wss://eventsub.wss.twitch.tv/ws"

var errRevoked = errors.New("subscription revoked")

type timing struct {
	welcome time.Duration // wait for session_welcome, dialing included
	grace   time.Duration // network slack on top of Twitch's keepalive window
	// Twitch drops a session that has not subscribed within 10s of welcome.
	subscribe     time.Duration
	validateEvery time.Duration // Twitch requires an hourly token validation
	healthyAfter  time.Duration // a session this old resets the backoff
	backoffBase   time.Duration
	backoffCap    time.Duration
	needsOwner    time.Duration // only a new authorization, config or unban fixes these
}

var defaultTiming = timing{
	welcome:       10 * time.Second,
	grace:         5 * time.Second,
	subscribe:     8 * time.Second,
	validateEvery: time.Hour,
	healthyAfter:  time.Minute,
	backoffBase:   time.Second,
	backoffCap:    2 * time.Minute,
	needsOwner:    5 * time.Minute,
}

// listener keeps one chat subscription alive over EventSub WebSockets.
type listener struct {
	url    string
	twitch *twitchClient
	onChat func(ctx context.Context, sentAt time.Time, ev chatEvent)
	timing timing
	log    *slog.Logger
	ready  atomic.Bool // true only while subscribed
}

func (l *listener) run(ctx context.Context) {
	failures := 0
	for {
		healthy, err := l.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if healthy {
			failures = 0
		}
		delay := l.timing.backoff(failures)
		failures++
		if errors.Is(err, errBadToken) || errors.Is(err, errRefused) {
			delay = l.timing.needsOwner
		}
		l.log.Error("not reading chat", "error", err, "retry_in", delay.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// backoff doubles up to the cap, with jitter over the upper half so the delay
// never collapses towards zero.
func (t timing) backoff(failures int) time.Duration {
	d := t.backoffBase
	for range failures {
		if d >= t.backoffCap {
			break
		}
		d *= 2
	}
	d = min(d, t.backoffCap)
	return d/2 + rand.N(d/2+1)
}

// session connects, subscribes and serves chat until the subscription is
// lost. healthy reports that it stayed subscribed for a while.
func (l *listener) session(ctx context.Context) (healthy bool, err error) {
	// Clips outlive a session, so chat is handled on the listener's context.
	handlers := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // closes every socket this session opened

	if err := l.twitch.validate(ctx); err != nil {
		return false, err
	}

	current := l.open(ctx, l.url)
	var first frame
	select {
	case first = <-current.frames:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if first.err != nil {
		return false, first.err
	}
	if first.msg.Metadata.MessageType != "session_welcome" {
		return false, fmt.Errorf("%w: first message was not a welcome", errUpstream)
	}
	subscribeCtx, done := context.WithTimeout(ctx, l.timing.subscribe)
	err = l.twitch.subscribe(subscribeCtx, first.msg.Payload.Session.ID)
	done()
	if err != nil {
		return false, err
	}

	// A rejection from before this session has already been acted on.
	select {
	case <-l.twitch.refreshRejected:
	default:
	}
	since := time.Now()
	l.ready.Store(true)
	l.log.Info("reading chat")
	defer func() {
		l.ready.Store(false)
		healthy = time.Since(since) >= l.timing.healthyAfter
	}()

	validateTick := time.NewTicker(l.timing.validateEvery)
	defer validateTick.Stop()
	validated := make(chan error, 1)

	var next *socket // the replacement, while Twitch moves the session
	currentFrames := current.frames
	var nextFrames chan frame
	var lost error
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case err := <-l.twitch.refreshRejected:
			return false, err
		case <-validateTick.C:
			go func() {
				select {
				case validated <- l.twitch.validate(ctx):
				default:
				}
			}()
		case err := <-validated:
			if errors.Is(err, errBadToken) {
				return false, err
			}
			if err != nil {
				l.log.Warn("could not validate the token", "error", err)
			}
		case f := <-currentFrames:
			if f.err != nil {
				if next == nil {
					return false, f.err
				}
				// The replacement may still take over the subscription.
				currentFrames, lost = nil, f.err
				continue
			}
			url, err := l.dispatch(handlers, f.msg)
			if err != nil {
				return false, err
			}
			if url != "" && next == nil {
				// The old socket keeps delivering until the new one is welcomed.
				next = l.open(ctx, url)
				nextFrames = next.frames
			}
		case f := <-nextFrames:
			if f.err != nil || f.msg.Metadata.MessageType != "session_welcome" {
				l.log.Warn("could not move to the new connection", "error", f.err)
				if currentFrames == nil {
					return false, lost
				}
				next.close()
				next, nextFrames = nil, nil
				continue
			}
			for drained := false; !drained && currentFrames != nil; {
				select {
				case old := <-currentFrames:
					if old.err != nil {
						drained = true
					} else if _, err := l.dispatch(handlers, old.msg); err != nil {
						return false, err
					}
				default:
					drained = true
				}
			}
			current.close()
			current, currentFrames = next, next.frames
			next, nextFrames = nil, nil
			l.log.Info("moved to a new connection")
		}
	}
}

// dispatch handles one message and returns the URL to move to, if asked to.
func (l *listener) dispatch(ctx context.Context, m *envelope) (string, error) {
	switch m.Metadata.MessageType {
	case "notification":
		if m.Metadata.SubscriptionType == "channel.chat.message" {
			// An unreadable time stays zero, which the age check rejects.
			sentAt, _ := time.Parse(time.RFC3339Nano, m.Metadata.MessageTimestamp)
			l.onChat(ctx, sentAt, m.Payload.Event)
		}
	case "session_reconnect":
		return m.Payload.Session.ReconnectURL, nil
	case "revocation":
		return "", fmt.Errorf("%w: %s", errRevoked, m.Payload.Subscription.Status)
	}
	return "", nil
}

type envelope struct {
	Metadata struct {
		MessageType      string `json:"message_type"`
		MessageTimestamp string `json:"message_timestamp"`
		SubscriptionType string `json:"subscription_type"`
	} `json:"metadata"`
	Payload struct {
		Session struct {
			ID               string `json:"id"`
			KeepaliveSeconds int    `json:"keepalive_timeout_seconds"`
			ReconnectURL     string `json:"reconnect_url"`
		} `json:"session"`
		Subscription struct {
			Status string `json:"status"`
		} `json:"subscription"`
		Event chatEvent `json:"event"`
	} `json:"payload"`
}

type frame struct {
	msg *envelope
	err error
}

// socket is one WebSocket connection, read by its own goroutine. After an
// error frame nothing more is sent.
type socket struct {
	frames chan frame
	close  context.CancelFunc
}

func (l *listener) open(ctx context.Context, url string) *socket {
	ctx, cancel := context.WithCancel(ctx)
	s := &socket{frames: make(chan frame, 16), close: cancel}
	go l.read(ctx, url, s.frames)
	return s
}

func (l *listener) read(ctx context.Context, url string, frames chan<- frame) {
	send := func(f frame) bool {
		select {
		case frames <- f:
			return true
		case <-ctx.Done():
			return false
		}
	}
	welcomeBy := time.Now().Add(l.timing.welcome)
	dialCtx, done := context.WithDeadline(ctx, welcomeBy)
	dialer := &websocket.Dialer{Proxy: http.ProxyFromEnvironment}
	conn, resp, err := dialer.DialContext(dialCtx, url, nil)
	done()
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		// The dial error can quote the URL, which names the session.
		send(frame{err: fmt.Errorf("%w: connect failed", errUpstream)})
		return
	}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = conn.Close()
	})
	defer func() {
		if stop() {
			_ = conn.Close()
		}
	}()
	conn.SetReadLimit(1 << 18)

	window := time.Duration(0)
	for {
		// Only data messages move the deadline: Twitch's pings do not count
		// towards its keepalive window.
		deadline := welcomeBy
		if window > 0 {
			deadline = time.Now().Add(window)
		}
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			send(frame{err: fmt.Errorf("%w: connection lost: %v", errUpstream, err)})
			return
		}
		m := &envelope{}
		if json.Unmarshal(data, m) != nil {
			send(frame{err: fmt.Errorf("%w: unreadable message", errUpstream)})
			return
		}
		if m.Metadata.MessageType == "session_welcome" {
			window = time.Duration(m.Payload.Session.KeepaliveSeconds)*time.Second + l.timing.grace
		}
		if !send(frame{msg: m}) {
			return
		}
	}
}
