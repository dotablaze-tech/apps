package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const (
	broadcaster = "123"
	botID       = "456"
)

func config(command string) settings {
	return settings{command: command, broadcaster: broadcaster, botID: botID}
}

// secrets must never show up in a log line.
var secrets = []string{"cs-SECRET", "rt-SECRET", "rt2-SECRET", "at-SECRET", "sess-SECRET", "chat-SECRET"}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func testLog(t *testing.T) (*slog.Logger, *syncBuffer) {
	out := &syncBuffer{}
	t.Cleanup(func() {
		for _, secret := range secrets {
			if strings.Contains(out.String(), secret) {
				t.Errorf("log contains %q:\n%s", secret, out)
			}
		}
	})
	return slog.New(slog.NewJSONHandler(out, nil)), out
}

// fakeTwitch stands in for Twitch's HTTP API and its EventSub WebSocket.
type fakeTwitch struct {
	tokenCalls, createCalls, getCalls, validateCalls atomic.Int32

	mu                           sync.Mutex
	createStatus, refreshStatus  int
	rejectFirstToken, neverReady bool
	rotate                       bool
	scopes                       []string
	userID                       string
	dropReason                   string
	subscribeStatus              int
	stallSubscribe               bool
	errorMessage                 string
	subscriptions                []map[string]any
	clipChannels                 []string

	sent  chan map[string]string
	conns chan *websocket.Conn
	srv   *httptest.Server
}

func newFake(t *testing.T) *fakeTwitch {
	f := &fakeTwitch{
		scopes: []string{"user:write:chat", "clips:edit", "user:read:chat"},
		userID: botID,
		sent:   make(chan map[string]string, 32),
		conns:  make(chan *websocket.Conn, 32),
	}
	routes := f.handler()
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Revoking would end authorizations the account holds for other uses.
		if strings.Contains(r.URL.Path, "revoke") {
			t.Errorf("called %s", r.URL.Path)
		}
		routes.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTwitch) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fakeTwitch) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenCalls.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.refreshStatus != 0 {
			http.Error(w, "rt-SECRET cs-SECRET", f.refreshStatus)
			return
		}
		_ = r.ParseForm()
		if !strings.HasPrefix(r.Form.Get("refresh_token"), "rt") || r.Form.Get("client_secret") != "cs-SECRET" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		body := map[string]any{"access_token": "at-SECRET", "expires_in": 3600, "refresh_token": "rt-SECRET"}
		if f.rotate {
			body["refresh_token"] = "rt2-SECRET"
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /oauth2/validate", func(w http.ResponseWriter, r *http.Request) {
		f.validateCalls.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "OAuth at-SECRET" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"scopes": f.scopes, "user_id": f.userID})
	})
	api := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer at-SECRET" || r.Header.Get("Client-Id") != "cid" {
				http.Error(w, "no", http.StatusUnauthorized)
				return
			}
			h(w, r)
		})
	}
	api("POST /helix/eventsub/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.subscriptions = append(f.subscriptions, body)
		stall := f.stallSubscribe
		f.mu.Unlock()
		if stall {
			<-r.Context().Done()
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.subscribeStatus != 0 {
			w.WriteHeader(f.subscribeStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": f.errorMessage})
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	api("POST /helix/chat/messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		reason := f.dropReason
		f.mu.Unlock()
		f.sent <- body
		result := map[string]any{"is_sent": reason == ""}
		if reason != "" {
			result["drop_reason"] = map[string]string{"code": reason, "message": "not posted"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{result}})
	})
	api("POST /helix/clips", func(w http.ResponseWriter, r *http.Request) {
		n := f.createCalls.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.rejectFirstToken && n == 1 {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		f.clipChannels = append(f.clipChannels, r.URL.Query().Get("broadcaster_id"))
		if f.createStatus != 0 {
			w.WriteHeader(f.createStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": f.errorMessage})
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "CLIP1"}}})
	})
	api("GET /helix/clips", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		// Twitch returns an empty list until the clip finishes processing.
		if f.getCalls.Add(1) < 2 || f.neverReady {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "CLIP1"}}})
	})
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.conns <- conn
	})
	return mux
}

func (f *fakeTwitch) client(log *slog.Logger) *twitchClient {
	c := newTwitchClient("cid", "cs-SECRET", "rt-SECRET", broadcaster, botID, log)
	c.authURL = f.srv.URL
	c.apiURL = f.srv.URL + "/helix"
	c.poll = 10 * time.Millisecond
	return c
}

func (f *fakeTwitch) wsURL() string {
	return "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/ws"
}

func (f *fakeTwitch) subscribed() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.subscriptions
}

// accept waits for the bot's next WebSocket connection.
func (f *fakeTwitch) accept(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case conn := <-f.conns:
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	case <-time.After(5 * time.Second):
		t.Fatal("no connection")
		return nil
	}
}

func (f *fakeTwitch) reply(t *testing.T) map[string]string {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no chat reply")
		return nil
	}
}

func (f *fakeTwitch) silent(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.sent:
		t.Errorf("unexpected chat reply %q", m["message"])
	case <-time.After(100 * time.Millisecond):
	}
}

func push(t *testing.T, conn *websocket.Conn, messageType string, payload any) {
	t.Helper()
	metadata := map[string]any{
		"message_type":      messageType,
		"message_timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	}
	if messageType == "notification" {
		metadata["subscription_type"] = "channel.chat.message"
	}
	if err := conn.WriteJSON(map[string]any{"metadata": metadata, "payload": payload}); err != nil {
		t.Fatal(err)
	}
}

func welcome(t *testing.T, conn *websocket.Conn, keepalive int) {
	t.Helper()
	push(t, conn, "session_welcome", map[string]any{
		"session": map[string]any{"id": "sess-SECRET", "keepalive_timeout_seconds": keepalive},
	})
}

var messageIDs atomic.Int32

func event(chatterID, login, text string, badges ...string) chatEvent {
	ev := chatEvent{ChatterID: chatterID, ChatterLogin: login, MessageID: "m" + time.Duration(messageIDs.Add(1)).String()}
	ev.Message.Text = text
	for _, b := range badges {
		ev.Badges = append(ev.Badges, badge{SetID: b})
	}
	return ev
}

func say(t *testing.T, conn *websocket.Conn, ev chatEvent) {
	t.Helper()
	push(t, conn, "notification", map[string]any{"event": ev})
}

// startListener runs the real listener and bot against the fake.
func startListener(t *testing.T, f *fakeTwitch, tune func(*listener)) (*listener, *syncBuffer) {
	log, out := testLog(t)
	twitch := f.client(log)
	b := newBot(config("!clip"), twitch, log)
	b.replies.gap = 0
	l := &listener{url: f.wsURL(), twitch: twitch, onChat: b.handle, log: log, timing: timing{
		welcome:       2 * time.Second,
		grace:         time.Second,
		subscribe:     2 * time.Second,
		validateEvery: time.Hour,
		healthyAfter:  time.Minute,
		backoffBase:   10 * time.Millisecond,
		backoffCap:    40 * time.Millisecond,
		needsOwner:    200 * time.Millisecond,
	}}
	if tune != nil {
		tune(l)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		b.pending.Wait()
	})
	return l, out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
