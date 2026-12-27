package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// connect takes the bot through welcome and subscribe.
func connect(t *testing.T, f *fakeTwitch, l *listener, keepalive int) *websocket.Conn {
	t.Helper()
	conn := f.accept(t)
	welcome(t, conn, keepalive)
	eventually(t, "ready", l.ready.Load)
	return conn
}

func TestSubscribesToChatAndReplies(t *testing.T) {
	f := newFake(t)
	l, out := startListener(t, f, nil)
	conn := f.accept(t)
	if l.ready.Load() {
		t.Error("ready before subscribing")
	}
	welcome(t, conn, 30)
	eventually(t, "ready", l.ready.Load)

	sub := f.subscribed()[0]
	condition, transport := sub["condition"].(map[string]any), sub["transport"].(map[string]any)
	if sub["type"] != "channel.chat.message" || sub["version"] != "1" ||
		condition["broadcaster_user_id"] != broadcaster || condition["user_id"] != botID ||
		transport["method"] != "websocket" || transport["session_id"] != "sess-SECRET" {
		t.Errorf("bad subscription %v", sub)
	}

	ev := event("7", "viewer1", "!clip chat-SECRET")
	say(t, conn, ev)
	got := f.reply(t)
	want := map[string]string{
		"broadcaster_id":          broadcaster,
		"sender_id":               botID,
		"message":                 "Clip by viewer1: https://clips.twitch.tv/CLIP1",
		"reply_parent_message_id": ev.MessageID,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	f.set(func() {
		if len(f.clipChannels) != 1 || f.clipChannels[0] != broadcaster {
			t.Errorf("clipped channels %v, want the broadcaster's", f.clipChannels)
		}
	})
	if !strings.Contains(out.String(), "clip created") {
		t.Errorf("clip not logged: %s", out)
	}
}

func TestReconnectHandsOverWithoutResubscribing(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, nil)
	old := connect(t, f, l, 30)

	push(t, old, "session_reconnect", map[string]any{
		"session": map[string]any{"id": "sess-SECRET", "reconnect_url": f.wsURL() + "?sess-SECRET"},
	})
	replacement := f.accept(t)

	// Until the new connection is welcomed, the old one must stay open and read.
	say(t, old, event("7", "viewer1", "!clip off", "moderator"))
	if m := f.reply(t); m["message"] != "Clipping is off." {
		t.Fatalf("old connection not served: %q", m["message"])
	}
	welcome(t, replacement, 30)
	_ = old.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := old.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Errorf("old connection not closed: %v", err)
	}
	// The off switch and the socket both carried over.
	say(t, replacement, event("7", "viewer1", "!clip on", "moderator"))
	if m := f.reply(t); m["message"] != "Clipping is on." {
		t.Errorf("got %q", m["message"])
	}
	if n := len(f.subscribed()); n != 1 {
		t.Errorf("subscribed %d times, want 1", n)
	}
	if !l.ready.Load() {
		t.Error("not ready after handover")
	}
}

func TestReconnectSurvivesOldConnectionClosingFirst(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, nil)
	old := connect(t, f, l, 30)
	push(t, old, "session_reconnect", map[string]any{"session": map[string]any{"reconnect_url": f.wsURL()}})
	replacement := f.accept(t)
	_ = old.Close()
	time.Sleep(50 * time.Millisecond)
	welcome(t, replacement, 30)
	say(t, replacement, event("7", "viewer1", "!clip"))
	f.reply(t)
	if n := len(f.subscribed()); n != 1 {
		t.Errorf("subscribed %d times, want 1", n)
	}
}

func TestDroppedConnectionResubscribes(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, nil)
	connect(t, f, l, 30).Close()
	again := f.accept(t)
	eventually(t, "not ready", func() bool { return !l.ready.Load() })
	welcome(t, again, 30)
	eventually(t, "ready again", l.ready.Load)
	if n := len(f.subscribed()); n != 2 {
		t.Errorf("subscribed %d times, want 2", n)
	}
}

func TestRevocationGoesNotReadyAndStartsOver(t *testing.T) {
	f := newFake(t)
	l, out := startListener(t, f, nil)
	conn := connect(t, f, l, 30)
	push(t, conn, "revocation", map[string]any{"subscription": map[string]any{"status": "authorization_revoked"}})
	f.accept(t)
	if l.ready.Load() {
		t.Error("ready after revocation")
	}
	if !strings.Contains(out.String(), "authorization_revoked") {
		t.Errorf("revocation reason not logged: %s", out)
	}
}

func TestSilenceBeyondKeepaliveReconnects(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, func(l *listener) { l.timing.grace = 100 * time.Millisecond })
	conn := connect(t, f, l, 1)
	// Keepalives hold the connection past the window; pings must not.
	for range 4 {
		time.Sleep(400 * time.Millisecond)
		push(t, conn, "session_keepalive", map[string]any{})
	}
	if len(f.conns) != 0 {
		t.Fatal("reconnected although keepalives arrived")
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
				_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
			}
		}
	}()
	start := time.Now()
	f.accept(t)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("took %s to give up on a silent connection", waited)
	}
}

func TestFailedRefreshBacksOffAndStaysNotReady(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		most   int32
	}{
		"server error": {http.StatusInternalServerError, 40},
		"rejected":     {http.StatusBadRequest, 4},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.refreshStatus = tc.status
			l, out := startListener(t, f, nil)
			time.Sleep(500 * time.Millisecond)
			if n := f.tokenCalls.Load(); n < 2 || n > tc.most {
				t.Errorf("%d refresh attempts in 500ms, want 2 to %d", n, tc.most)
			}
			if l.ready.Load() || len(f.conns) != 0 {
				t.Error("connected without a token")
			}
			if !strings.Contains(out.String(), "refresh") {
				t.Errorf("failure not logged: %s", out)
			}
		})
	}
}

// Another instance sharing the refresh token may replace it at any time.
func TestRefreshRejectedMidSessionGoesNotReady(t *testing.T) {
	f := newFake(t)
	l, out := startListener(t, f, func(l *listener) { l.timing.needsOwner = time.Minute })
	conn := connect(t, f, l, 30)
	f.set(func() {
		f.refreshStatus = http.StatusBadRequest
		f.rejectFirstToken = true
	})
	say(t, conn, event("7", "viewer1", "!clip"))
	eventually(t, "not ready", func() bool { return !l.ready.Load() })
	eventually(t, "logged", func() bool { return strings.Contains(out.String(), "replaced or revoked") })
}

func TestWrongScopesOrUserStaysNotReady(t *testing.T) {
	for name, change := range map[string]func(*fakeTwitch){
		"missing scope": func(f *fakeTwitch) { f.scopes = []string{"clips:edit", "user:read:chat"} },
		"extra scope": func(f *fakeTwitch) {
			f.scopes = []string{"clips:edit", "user:read:chat", "user:write:chat", "channel:manage:broadcast"}
		},
		"other user":    func(f *fakeTwitch) { f.userID = "999" },
		"channel owner": func(f *fakeTwitch) { f.userID = broadcaster },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			change(f)
			l, out := startListener(t, f, nil)
			time.Sleep(500 * time.Millisecond)
			if l.ready.Load() || len(f.conns) != 0 {
				t.Error("connected with an unusable token")
			}
			if n := f.validateCalls.Load(); n < 2 || n > 4 {
				t.Errorf("%d validations in 500ms, want a slow retry", n)
			}
			if !strings.Contains(out.String(), "twitch token unusable") {
				t.Errorf("no clear error: %s", out)
			}
		})
	}
}

func TestStalledSubscriptionIsAbandoned(t *testing.T) {
	f := newFake(t)
	f.stallSubscribe = true
	l, _ := startListener(t, f, func(l *listener) { l.timing.subscribe = 100 * time.Millisecond })
	welcome(t, f.accept(t), 30)
	start := time.Now()
	f.accept(t)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("waited %s for the subscription", waited)
	}
	if l.ready.Load() {
		t.Error("ready without a subscription")
	}
}

func TestAClipOutlivesItsSession(t *testing.T) {
	f := newFake(t)
	f.neverReady = true
	l, _ := startListener(t, f, nil)
	conn := connect(t, f, l, 30)
	say(t, conn, event("7", "viewer1", "!clip"))
	eventually(t, "the clip to be in progress", func() bool { return f.getCalls.Load() > 0 })
	_ = conn.Close()
	welcome(t, f.accept(t), 30)
	f.set(func() { f.neverReady = false })
	if m := f.reply(t); !strings.Contains(m["message"], "clips.twitch.tv/CLIP1") {
		t.Errorf("got %q", m["message"])
	}
}

func TestHandoverHandlesWhatTheOldConnectionStillHolds(t *testing.T) {
	const held = 12 // enough that an unordered select cannot take them all first
	f := newFake(t)
	seen := make(chan string, held+1)
	blocked := make(chan struct{})
	release := make(chan struct{})
	l, _ := startListener(t, f, func(l *listener) {
		l.onChat = func(_ context.Context, _ time.Time, ev chatEvent) {
			if ev.Message.Text == "block" {
				close(blocked)
				<-release
			}
			seen <- ev.Message.Text
		}
	})
	old := connect(t, f, l, 30)
	push(t, old, "session_reconnect", map[string]any{"session": map[string]any{"reconnect_url": f.wsURL()}})
	replacement := f.accept(t)

	// While the listener is busy, both connections queue up.
	say(t, old, event("7", "v", "block"))
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("the listener never handled the first message")
	}
	for range held {
		say(t, old, event("7", "v", "held"))
	}
	welcome(t, replacement, 30)
	time.Sleep(200 * time.Millisecond)
	close(release)

	for i := range held + 1 {
		select {
		case <-seen:
		case <-time.After(2 * time.Second):
			t.Fatalf("handled %d of %d messages from the old connection", i, held+1)
		}
	}
}

// A dial error quotes an unparsable URL whole, session and all.
func TestBadReconnectURLIsNotLogged(t *testing.T) {
	f := newFake(t)
	l, out := startListener(t, f, nil)
	old := connect(t, f, l, 30)
	push(t, old, "session_reconnect", map[string]any{
		"session": map[string]any{"reconnect_url": "ws://127.0.0.1/%zz?sess-SECRET"},
	})
	eventually(t, "the failure to be logged", func() bool {
		return strings.Contains(out.String(), "could not move to the new connection")
	})
}

func TestSaysNothingUntilACommand(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, nil)
	conn := connect(t, f, l, 30)
	say(t, conn, event("7", "v", "hello"))
	f.silent(t)
}

func TestRefusedSubscriptionStaysNotReady(t *testing.T) {
	f := newFake(t)
	f.subscribeStatus = http.StatusForbidden
	f.errorMessage = "subscription missing proper authorization at-SECRET"
	l, out := startListener(t, f, nil)
	// Welcome whatever connects, so that every attempt reaches the subscription.
	for deadline := time.After(500 * time.Millisecond); ; {
		select {
		case conn := <-f.conns:
			defer conn.Close()
			welcome(t, conn, 30)
			continue
		case <-deadline:
		}
		break
	}
	if l.ready.Load() {
		t.Error("ready without a subscription")
	}
	if n := len(f.subscribed()); n < 2 || n > 4 {
		t.Errorf("%d subscription attempts in 500ms, want a slow retry", n)
	}
	for _, want := range []string{"status 403", "missing proper authorization [redacted]", "banned"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log lacks %q: %s", want, out)
		}
	}
	f.silent(t)
}

func TestTokenIsRevalidatedWhileConnected(t *testing.T) {
	f := newFake(t)
	l, _ := startListener(t, f, func(l *listener) {
		l.timing.validateEvery = 50 * time.Millisecond
		l.timing.needsOwner = time.Minute
	})
	connect(t, f, l, 30)
	eventually(t, "a second validation", func() bool { return f.validateCalls.Load() >= 3 })
	if !l.ready.Load() {
		t.Fatal("dropped a good session")
	}
	f.set(func() { f.scopes = nil })
	eventually(t, "not ready", func() bool { return !l.ready.Load() })
}

func TestBackoffGrowsToCapWithJitter(t *testing.T) {
	tm := timing{backoffBase: time.Second, backoffCap: 8 * time.Second}
	for failures, ceiling := range []time.Duration{1, 2, 4, 8, 8, 8} {
		ceiling *= time.Second
		for range 50 {
			if d := tm.backoff(failures); d < ceiling/2 || d > ceiling {
				t.Fatalf("failure %d: %s outside [%s, %s]", failures, d, ceiling/2, ceiling)
			}
		}
	}
	if d := tm.backoff(1000); d > 8*time.Second || d < 4*time.Second {
		t.Errorf("no cap: %s", d)
	}
}

func TestStopsWhileWaitingForAWelcome(t *testing.T) {
	f := newFake(t)
	startListener(t, f, func(l *listener) { l.timing.welcome = time.Minute })
	f.accept(t)
}
