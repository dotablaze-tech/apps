//go:build e2e && linux

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Twitch's own CLI plays Twitch here. It has no chat event, chat
// sending, chat permissions or refresh, so chat is added to its socket and the
// rest stays ours.
type official struct {
	*world
	cli, home     string
	bot, streamer string
	id, secret    string

	send     sync.Mutex
	toBot    *websocket.Conn
	sessions []string
	bodies   []map[string]any
	answers  []int
	urls     []string
	created  []string
}

const (
	socketPort = "18081"
	apiPort    = "18082"
)

func (o *official) command(args ...string) *exec.Cmd {
	c := child(exec.Command(o.cli, args...))
	c.Env = append(os.Environ(), "HOME="+o.home)
	return c
}

func (o *official) serve(args ...string) {
	o.t.Helper()
	c := o.command(args...)
	if err := follow(context.Background(), c, func(s string) {
		if testing.Verbose() {
			fmt.Println("twitch-cli:", s)
		}
	}); err != nil {
		o.t.Fatal(err)
	}
	o.t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
}

func (o *official) units(kind string) []map[string]any {
	var body struct{ Data []map[string]any }
	o.until("the mock API's "+kind, 10*time.Second, func() bool {
		resp, err := http.Get("http://127.0.0.1:" + apiPort + "/units/" + kind)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(&body) == nil && len(body.Data) > 0
	})
	return body.Data
}

func (o *official) relay(rw http.ResponseWriter, r *http.Request) bool {
	target := "ws://127.0.0.1:" + socketPort + "/ws"
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	server, _, err := websocket.DefaultDialer.Dial(target, nil)
	if err != nil {
		http.Error(rw, "", http.StatusBadGateway)
		return true
	}
	client, err := o.upgrade.Upgrade(rw, r, nil)
	if err != nil {
		return true
	}
	o.set(func() { o.urls = append(o.urls, r.URL.RawQuery) })
	go func() {
		defer server.Close()
		for {
			if _, _, err := client.ReadMessage(); err != nil {
				return
			}
		}
	}()
	defer client.Close()
	for {
		_, data, err := server.ReadMessage()
		if err != nil {
			if e, ok := err.(*websocket.CloseError); ok {
				_ = client.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(e.Code, e.Text), time.Now().Add(time.Second))
				time.Sleep(100 * time.Millisecond)
			}
			return true
		}
		var m struct {
			Metadata struct {
				Type string `json:"message_type"`
			}
			Payload struct{ Session struct{ ID string } }
		}
		_ = json.Unmarshal(data, &m)
		data = bytes.ReplaceAll(data, []byte("ws://127.0.0.1:"+socketPort+"/ws"), []byte("wss://eventsub.wss.twitch.tv/ws"))
		o.send.Lock()
		if m.Metadata.Type == "session_welcome" {
			o.toBot, o.sessions = client, append(o.sessions, m.Payload.Session.ID)
		}
		err = client.WriteMessage(websocket.TextMessage, data)
		o.send.Unlock()
		if err != nil {
			return true
		}
	}
}

func (o *official) forward(rw http.ResponseWriter, r *http.Request, target string, body []byte) int {
	req, _ := http.NewRequest(r.Method, target, bytes.NewReader(body))
	req.Header = r.Header.Clone()
	req.Header.Set("Client-Id", o.id)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(rw, "", http.StatusBadGateway)
		return 0
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	status := resp.StatusCode
	if r.URL.Path == "/helix/clips" && r.Method == http.MethodPost && status == 200 {
		status = http.StatusAccepted // the mock answers 200 where Twitch documents 202
		var made struct{ Data []struct{ ID string } }
		_ = json.Unmarshal(out, &made)
		o.set(func() { o.created = append(o.created, made.Data[0].ID) })
	}
	rw.WriteHeader(status)
	_, _ = rw.Write(out)
	return status
}

func (o *official) tell(l line) {
	o.t.Helper()
	o.send.Lock()
	defer o.send.Unlock()
	if err := o.toBot.WriteJSON(chatFrame(l)); err != nil {
		o.t.Fatal(err)
	}
}

func (o *official) subscribed(n int) func() bool {
	return func() bool {
		got := o.get(func() int { return len(o.answers) })
		return got == n && o.isReady()
	}
}

func (o *official) control(args ...string) {
	o.t.Helper()
	out, err := o.command(append([]string{"event", "websocket"}, args...)...).CombinedOutput()
	if err != nil || strings.Contains(strings.ToLower(string(out)), "error") {
		o.t.Fatalf("twitch %v: %v %s", args, err, out)
	}
}

func (o *official) session() string {
	o.send.Lock()
	defer o.send.Unlock()
	return o.sessions[len(o.sessions)-1]
}

func TestAgainstTwitchCLI(t *testing.T) {
	cli := os.Getenv("TWITCH_CLI")
	if cli == "" {
		t.Skip("set TWITCH_CLI to the twitch-cli binary")
	}
	t.Parallel()
	o := &official{world: newWorld(t), cli: cli, home: t.TempDir()}
	if out, err := o.command("mock-api", "generate", "-c", "10").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	o.serve("mock-api", "start", "-p", apiPort)
	o.serve("event", "websocket", "start-server", "-p", socketPort, "--require-subscription")
	client := o.units("clients")[0]
	o.id, o.secret = client["ID"].(string), client["Secret"].(string)
	o.streamer = o.units("streams")[0]["user_id"].(string)
	for _, u := range o.units("users") {
		if o.bot = u["id"].(string); o.bot != o.streamer {
			break
		}
	}

	o.onToken = func(rw http.ResponseWriter, r *http.Request) bool {
		resp, err := http.Post("http://127.0.0.1:"+apiPort+"/auth/authorize?"+url.Values{"client_id": {o.id}, "client_secret": {o.secret},
			"grant_type": {"user_token"}, "user_id": {o.bot}, "scope": {"clips:edit"}}.Encode(), "", nil)
		if err != nil {
			return refuse(502, "")(rw, r)
		}
		defer resp.Body.Close()
		var got map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&got)
		got["refresh_token"] = refreshToken
		o.set(func() {
			o.access, _ = got["access_token"].(string)
			o.issued++
			if o.access != "" {
				o.secrets = append(o.secrets, o.access)
			}
		})
		answer(rw, resp.StatusCode, got)
		return true
	}
	o.userID = o.bot
	o.onSubscribe = func(rw http.ResponseWriter, r *http.Request) bool {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		o.set(func() {
			o.bodies = append(o.bodies, map[string]any{"type": body["type"], "condition": body["condition"]})
		})
		body["type"] = "channel.ban" // the CLI does not know chat subscriptions
		raw, _ := json.Marshal(body)
		status := o.forward(rw, r, "http://127.0.0.1:"+socketPort+"/eventsub/subscriptions", raw)
		o.set(func() { o.answers = append(o.answers, status) })
		return true
	}
	clips := func(rw http.ResponseWriter, r *http.Request) bool {
		o.forward(rw, r, "http://127.0.0.1:"+apiPort+"/mock/clips?"+r.URL.RawQuery, nil)
		return true
	}
	o.onCreate, o.onGet, o.onSocket = clips, clips, o.relay
	o.onChat = func(rw http.ResponseWriter, r *http.Request) bool {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		o.set(func() { o.chats = append(o.chats, sent{time.Now(), body["message"], body["reply_parent_message_id"]}) })
		answer(rw, 200, map[string]any{"data": []any{map[string]any{"message_id": "m", "is_sent": true}}})
		return true
	}
	o.start("TWITCH_CLIENT_ID="+clientID, "TWITCH_BROADCASTER_ID="+o.streamer, "TWITCH_BOT_ID="+o.bot)

	o.until("the CLI accepts the subscription", 15*time.Second, o.subscribed(1))
	want := map[string]any{"type": "channel.chat.message", "condition": map[string]any{"broadcaster_user_id": o.streamer, "user_id": o.bot}}
	if got := fmt.Sprint(o.bodies[0]); got != fmt.Sprint(want) {
		t.Errorf("subscribed with %s", got)
	}
	o.tell(line{id: "one", chatter: "10", login: "viewer", text: "!clip"})
	o.until("a clip in the CLI's database", 10*time.Second, func() bool { return o.get(func() int { return len(o.created) }) == 1 })
	o.expectReply("Clip by viewer: https://clips.twitch.tv/"+o.created[0], "one", 10*time.Second)

	// The CLI moves everyone, then cuts the old connections 30s later.
	o.control("reconnect")
	o.until("moved", 10*time.Second, func() bool { return o.logged("moved to a new connection") })
	if !strings.Contains(o.urls[1], "reconnect_id=") {
		t.Errorf("moved to %q", o.urls[1])
	}
	time.Sleep(32 * time.Second)
	if n := o.get(func() int { return len(o.answers) }); n != 1 || !o.isReady() {
		t.Errorf("subscribed %d times across a move, ready %v", n, o.isReady())
	}
	o.tell(line{id: "two", chatter: "11", login: "other", text: "!clip"})
	o.until("a second clip", 10*time.Second, func() bool { return len(o.replies()) == 2 })

	o.control("close", "--session="+o.session(), "--reason=4000")
	o.until("back after an internal error", 15*time.Second, o.subscribed(2))
	o.control("keepalive", "--session="+o.session(), "--enabled=false")
	o.until("back after silence", 30*time.Second, o.subscribed(3))
	for _, s := range o.answers {
		if s != http.StatusAccepted {
			t.Errorf("the CLI answered %v", o.answers)
		}
	}
}
