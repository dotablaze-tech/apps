//go:build e2e && linux

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestViewerAsksForAClip(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.readyAfter = 1
	w.start()
	w.ready()
	w.say(line{id: "chat", chatter: "10", login: "viewer", text: "nice clip!"})
	w.say(line{id: "old", chatter: "11", login: "late", text: "!clip", age: 40 * time.Second})
	w.say(line{id: "shared", chatter: "12", login: "guest", text: "!clip", source: "999"})
	w.say(line{id: "own", chatter: botID, login: "dotablazebot", text: "!clip"})
	w.say(line{id: "one", chatter: "13", login: "viewer", text: "!CLIP that was great"})
	w.expectReply("Clip by viewer: https://clips.twitch.tv/Clip1", "one", 15*time.Second)
	// The channel cooldown is running.
	w.say(line{id: "two", chatter: "14", login: "other", text: "!clip"})
	time.Sleep(3 * time.Second)
	if n := w.get(func() int { return w.clips }); n != 1 || len(w.replies()) != 1 {
		t.Errorf("%d clips and %d replies, want one of each", n, len(w.replies()))
	}
	// The channel cooldown ends after 30s, the first viewer's own after 60s.
	time.Sleep(28 * time.Second)
	// Twitch delivers at least once. A new viewer's name on it, with both
	// cooldowns clear, leaves only deduplication to stop a second clip.
	w.say(line{id: "one", chatter: "15", login: "third", text: "!clip"})
	time.Sleep(time.Second)
	if n := w.get(func() int { return w.clips }); n != 1 {
		t.Errorf("%d clips after a redelivery, want 1", n)
	}
	w.say(line{id: "three", chatter: "13", login: "viewer", text: "!clip"})
	w.say(line{id: "four", chatter: "14", login: "other", text: "!clip"})
	w.expectReply("Clip by other: https://clips.twitch.tv/Clip2", "four", 15*time.Second)
	if w.logged("great") {
		t.Error("chat text reached the log")
	}
}

func TestWhoMaySwitchClippingOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	w.say(line{id: "v", chatter: "10", login: "viewer", text: "!clip off"})
	w.say(line{id: "m", chatter: "11", login: "mod", text: "!clip off", badge: "moderator"})
	w.expectReply("Clipping is off.", "m", 5*time.Second)
	w.say(line{id: "c", chatter: "12", login: "viewer", text: "!clip"})
	time.Sleep(time.Second)
	if n := w.get(func() int { return w.clips }); n != 0 {
		t.Errorf("%d clips while off", n)
	}
	w.say(line{id: "b", chatter: broadcaster, login: "dotablaze", text: "!clip on"})
	w.expectReply("Clipping is on.", "b", 5*time.Second)
	w.say(line{id: "d", chatter: "12", login: "viewer", text: "!clip"})
	w.expectReply("Clip by viewer: https://clips.twitch.tv/Clip1", "d", 10*time.Second)
	if n := len(w.replies()); n != 3 {
		t.Errorf("%d replies, want 3", n)
	}
}

func TestOwnerOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start("CLIP_ALLOW=broadcaster", "CLIP_COMMAND=!cliptest")
	w.ready()
	w.say(line{id: "a", chatter: "10", login: "viewer", text: "!cliptest"})
	w.say(line{id: "b", chatter: broadcaster, login: "dotablaze", text: "!clip"})
	time.Sleep(time.Second)
	if n := w.get(func() int { return w.clips }); n != 0 {
		t.Errorf("%d clips, want none", n)
	}
	w.say(line{id: "c", chatter: broadcaster, login: "dotablaze", text: "!cliptest"})
	w.expectReply("Clip by dotablaze: https://clips.twitch.tv/Clip1", "c", 10*time.Second)
}

func TestWhatChatIsToldWhenAClipFails(t *testing.T) {
	t.Parallel()
	const failed = "Clip failed, try again in a moment."
	for name, c := range map[string]struct {
		create func(http.ResponseWriter, *http.Request) bool
		stuck  bool
		reply  string
		within time.Duration
	}{
		"offline":      {refuse(404, "Clipping is not possible for an offline channel."), false, "Can't clip: the stream is offline.", 5 * time.Second},
		"not allowed":  {refuse(403, "User does not have permissions to Clip on this channel."), false, "Can't clip: this channel's clip settings don't allow it.", 5 * time.Second},
		"rate limited": {refuse(429, "Too Many Requests"), false, failed, 5 * time.Second},
		"Twitch down":  {refuse(503, "Service Unavailable"), false, failed, 5 * time.Second},
		"never served": {nil, true, failed, 35 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.onCreate = c.create
			if c.stuck {
				w.readyAfter = 1 << 30
			}
			w.start()
			w.ready()
			w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
			w.expectReply(c.reply, "one", c.within)
			if !w.isReady() {
				t.Error("a failed clip must not stop the chat reading")
			}
			if n := w.get(func() int { return w.clips }); n != 1 {
				t.Errorf("asked Twitch %d times for one request", n)
			}
		})
	}
}

func TestTokenIsUnusable(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(w *world)
		log    string
	}{
		"no clips:edit":      {func(w *world) { w.scopes = []string{"user:read:chat", "user:write:chat"} }, "scopes are [user:read:chat user:write:chat], need exactly"},
		"no user:read:chat":  {func(w *world) { w.scopes = []string{"clips:edit", "user:write:chat"} }, "scopes are [clips:edit user:write:chat], need exactly"},
		"no user:write:chat": {func(w *world) { w.scopes = []string{"clips:edit", "user:read:chat"} }, "scopes are [clips:edit user:read:chat], need exactly"},
		"one too many":       {func(w *world) { w.scopes = append(w.scopes, "channel:manage:broadcast") }, "need exactly"},
		"wrong account":      {func(w *world) { w.userID = broadcaster }, "does not belong to TWITCH_BOT_ID"},
		"revoked":            {func(w *world) { w.refresh = "another" }, "refresh rejected with 400"},
		"wrong secret":       {func(w *world) { w.onToken = refuse(403, "invalid client secret") }, "refresh rejected with 403"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			c.change(w)
			w.start()
			w.until("explains itself", 5*time.Second, func() bool { return w.logged(c.log) && w.logged(`"retry_in":"5m0s"`) })
			time.Sleep(3 * time.Second)
			if w.isReady() || w.status("/liveness") != 200 {
				t.Error("want alive but not ready")
			}
			if n := w.get(func() int { return w.dials + len(w.subscribes) }); n != 0 {
				t.Errorf("%d connections and subscriptions with an unusable token", n)
			}
		})
	}
}

func TestTwitchHasTroubleAtStart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]func(w *world, h func(http.ResponseWriter, *http.Request) bool){
		"refresh":   func(w *world, h func(http.ResponseWriter, *http.Request) bool) { w.onToken = h },
		"validate":  func(w *world, h func(http.ResponseWriter, *http.Request) bool) { w.onValidate = h },
		"connect":   func(w *world, h func(http.ResponseWriter, *http.Request) bool) { w.onSocket = h },
		"subscribe": func(w *world, h func(http.ResponseWriter, *http.Request) bool) { w.onSubscribe = h },
	} {
		for _, status := range []int{429, 503} {
			t.Run(fmt.Sprintf("%s %d", name, status), func(t *testing.T) {
				t.Parallel()
				w := newWorld(t)
				var calls []time.Time
				c(w, func(rw http.ResponseWriter, r *http.Request) bool {
					w.mu.Lock()
					calls = append(calls, time.Now())
					n := len(calls)
					w.mu.Unlock()
					return n <= 4 && refuse(status, "try later")(rw, r)
				})
				w.start()
				w.until("recovers", 30*time.Second, w.isReady)
				w.set(func() {
					if len(calls) != 5 {
						t.Fatalf("%d calls, want 5", len(calls))
					}
					if first, last := calls[1].Sub(calls[0]), calls[4].Sub(calls[3]); first < 400*time.Millisecond || last < 3*time.Second {
						t.Errorf("waited %s then %s: not backing off", first, last)
					}
				})
			})
		}
	}
}

func TestBotIsBanned(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// An explanation that quotes our secrets back must not carry them into the log.
	w.onSubscribe = func(rw http.ResponseWriter, r *http.Request) bool {
		echo := strings.Join([]string{clientSecret, refreshToken, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")}, " ")
		return refuse(403, "subscription missing proper authorization "+echo)(rw, r)
	}
	w.start()
	w.until("explains itself", 5*time.Second, func() bool {
		return w.logged("is the bot account banned from the channel?") && w.logged(`"retry_in":"5m0s"`)
	})
	if w.isReady() {
		t.Error("ready without a subscription")
	}
}

func TestTokenExpiresEarly(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	w.set(func() { w.access = "e2e-access-token-gone" })
	w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
	w.expectReply("Clip by viewer: https://clips.twitch.tv/Clip1", "one", 10*time.Second)
	if n := w.get(func() int { return w.issued }); n != 2 {
		t.Errorf("%d tokens issued, want 2", n)
	}
}

func TestTwitchReplacesTheRefreshToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refresh = "rotated-refresh"
	used := false // the old token works once
	w.onToken = func(rw http.ResponseWriter, r *http.Request) bool {
		_ = r.ParseForm()
		first := false
		w.set(func() {
			if !used && r.PostForm.Get("refresh_token") == refreshToken {
				used, first, w.access = true, true, "e2e-access-token-0"
			}
		})
		if !first {
			return false
		}
		answer(rw, 200, map[string]any{"access_token": "e2e-access-token-0", "refresh_token": "rotated-refresh", "expires_in": 14400})
		return true
	}
	w.start()
	w.ready()
	w.set(func() { w.access = "e2e-access-token-gone" })
	w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
	w.expectReply("Clip by viewer: https://clips.twitch.tv/Clip1", "one", 10*time.Second)
	if !w.logged("Twitch replaced the refresh token") {
		t.Error("the replacement is not in the log")
	}
}

func TestAuthorizationIsRevokedWhileRunning(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	w.set(func() { w.access, w.refresh = "e2e-access-token-gone", "gone" })
	w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
	w.until("stops looking healthy", 10*time.Second, func() bool { return !w.isReady() && w.logged("refresh rejected with 400") })
	if n := len(w.replies()); n != 0 {
		t.Errorf("%d replies without a token", n)
	}
}

func TestMessageIsDropped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.onChat = func(rw http.ResponseWriter, _ *http.Request) bool {
		answer(rw, 200, map[string]any{"data": []any{map[string]any{"message_id": "", "is_sent": false,
			"drop_reason": map[string]any{"code": "msg_duplicate", "message": "identical to the previous one"}}}})
		return true
	}
	w.start()
	w.ready()
	w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
	w.until("the reason in the log", 10*time.Second, func() bool { return w.logged("msg_duplicate") })
}

// A moderator hammering the switch is the only way to make the bot talk fast.
func TestReplyLimits(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	for i := range 20 {
		w.say(line{id: fmt.Sprint("t", i), chatter: "10", login: "mod", text: "!clip " + []string{"off", "on"}[i%2], badge: "moderator"})
	}
	time.Sleep(12 * time.Second)
	got := w.replies()
	if len(got) != 4 {
		t.Fatalf("%d replies within the window, want 4", len(got))
	}
	for i := 1; i < len(got); i++ {
		if gap := got[i].at.Sub(got[i-1].at); gap < 1900*time.Millisecond {
			t.Errorf("replies %s apart", gap)
		}
	}
}

func TestBusyChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	for i := range 5000 {
		w.say(line{id: fmt.Sprint("m", i), chatter: fmt.Sprint(100 + i), login: fmt.Sprint("viewer", i), text: []string{"hello there", "!clip"}[i%2]})
	}
	w.expectReply("Clip by viewer1: https://clips.twitch.tv/Clip1", "m1", 10*time.Second)
	time.Sleep(time.Second)
	if n := w.get(func() int { return w.clips }); n != 1 || !w.isReady() {
		t.Errorf("%d clips from a full chat, ready %v", n, w.isReady())
	}
}

func TestConnectionIsLost(t *testing.T) {
	t.Parallel()
	for name, cut := range map[string]func(w *world){
		"dropped": func(w *world) { w.sockets[w.latest].UnderlyingConn().Close() },
		"closed by Twitch": func(w *world) {
			_ = w.sockets[w.latest].WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4000, "internal server error"), time.Now().Add(time.Second))
		},
		"goes silent": func(w *world) { w.sockets[w.latest] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t).start()
			w.ready()
			w.set(func() { cut(w) })
			// Silence shows after the 10s keepalive window plus 5s of slack.
			w.until("a new session", 25*time.Second, func() bool { return w.get(func() int { return len(w.subscribes) }) == 2 && w.isReady() })
			w.say(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
			w.expectReply("Clip by viewer: https://clips.twitch.tv/Clip1", "one", 10*time.Second)
		})
	}
}

func TestSlowWelcome(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.hold = 12 * time.Second
	w.start()
	w.until("gives up on it", 12*time.Second, func() bool { return w.logged("connection lost") })
	w.set(func() { w.hold = 7 * time.Second })
	w.until("a slow one is fine", 25*time.Second, w.isReady)
}

func TestSubscriptionIsRevoked(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"authorization_revoked", "user_removed", "chat_user_banned"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t).start()
			w.ready()
			w.set(func() {
				if status == "authorization_revoked" {
					w.refresh, w.access = "gone", "gone"
				} else {
					w.onSubscribe = refuse(403, "subscription missing proper authorization")
				}
			})
			_ = w.write("session-1", stamp("revocation", map[string]any{"subscription": map[string]any{"id": "sub", "status": status, "type": "channel.chat.message"}}))
			w.until("waits for the owner", 10*time.Second, func() bool {
				return w.logged("subscription revoked: "+status) && w.logged(`"retry_in":"5m0s"`) && !w.isReady()
			})
		})
	}
}

func TestMissingSettings(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"CLIP_COMMAND", "CLIP_ALLOW", "TWITCH_CLIENT_ID", "TWITCH_CLIENT_SECRET", "TWITCH_REFRESH_TOKEN", "TWITCH_BROADCASTER_ID", "TWITCH_BOT_ID"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := child(exec.CommandContext(ctx, binary))
		cmd.Env = newWorld(t).env(name + "=")
		out, _ := cmd.CombinedOutput()
		cancel()
		if cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), name) {
			t.Errorf("without %s: exit %d, %q", name, cmd.ProcessState.ExitCode(), out)
		}
	}
}

func TestHealthcheckCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t).start()
	w.ready()
	check := child(exec.Command(binary, "healthcheck"))
	check.Env = []string{"PORT=" + w.probe}
	if out, err := check.CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
	down := child(exec.Command(binary, "healthcheck"))
	down.Env = []string{"PORT=" + unusedPort(t)}
	if out, err := down.CombinedOutput(); err == nil {
		t.Errorf("healthy with nothing listening: %s", out)
	}
}

// Runs for over an hour: the hourly token check, a token that really runs out
// and a chat that stays quiet in between.
func TestLongStream(t *testing.T) {
	if os.Getenv("CLIPBOT_LONG") == "" {
		t.Skip("set CLIPBOT_LONG=1 and -timeout 95m")
	}
	t.Parallel()
	w := newWorld(t)
	w.expiresIn = 3000
	w.start()
	w.ready()
	for i := range 5 {
		id := fmt.Sprint("long", i)
		w.say(line{id: id, chatter: "10", login: "viewer", text: "!clip"})
		w.expectReply(fmt.Sprintf("Clip by viewer: https://clips.twitch.tv/Clip%d", i+1), id, 15*time.Second)
		time.Sleep(16 * time.Minute)
	}
	w.set(func() {
		if w.dials != 1 || w.issued < 2 || w.validates < 2 {
			t.Errorf("%d connections, %d tokens, %d checks", w.dials, w.issued, w.validates)
		}
	})
}
