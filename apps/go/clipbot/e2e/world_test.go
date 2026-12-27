//go:build e2e && linux

// Package e2e runs the built bot, unchanged, against stand-ins for Twitch. The
// bot reaches them through HTTPS_PROXY with a throwaway certificate authority,
// so it uses its real addresses and real timings.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const (
	clientID     = "e2e-client-id"
	clientSecret = "e2e-client-secret-value"
	refreshToken = "e2e-refresh-token-value"
	broadcaster  = "1000001"
	botID        = "1000002"
	command      = "!clip"
)

var binary string

// child makes a process die with the test run, however that ends.
func child(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return c
}

func unusedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "clipbot-e2e")
	if err != nil {
		panic(err)
	}
	binary = os.Getenv("CLIPBOT_BINARY")
	if binary == "" {
		binary = filepath.Join(dir, "clipbot")
		build := exec.Command("go", "build", "-o", binary, "..")
		child(build)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			panic(string(out))
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type sent struct {
	at            time.Time
	text, replyTo string
}

// world is one stand-in Twitch and the bot running against it.
type world struct {
	t       *testing.T
	proxy   net.Listener
	ca      *x509.Certificate
	caKey   *ecdsa.PrivateKey
	caFile  string
	probe   string
	process *exec.Cmd
	exited  chan struct{}
	upgrade websocket.Upgrader

	mu         sync.Mutex
	out        bytes.Buffer
	strangers  []string // hosts the bot had no business calling
	secrets    []string // handed out besides the made-up ones below
	refresh    string   // the refresh token that works now
	access     string
	issued     int
	expiresIn  int
	scopes     []string
	userID     string
	hold       time.Duration // delays the welcome
	keepalive  int
	quiet      bool // no keepalives
	sockets    map[string]*websocket.Conn
	latest     string
	dials      int
	subscribes []time.Time
	validates  int
	chats      []sent
	clips      int
	polls      int
	readyAfter int // polls before a clip is served

	// Each returns true when it answered the request itself.
	onToken, onValidate, onSubscribe, onChat, onCreate, onGet, onSocket func(w http.ResponseWriter, r *http.Request) bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		t: t, refresh: refreshToken, expiresIn: 14400, keepalive: 10, userID: botID,
		scopes: []string{"clips:edit", "user:read:chat", "user:write:chat"}, sockets: map[string]*websocket.Conn{},
		exited: make(chan struct{}),
	}
	w.caKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "clipbot e2e"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &w.caKey.PublicKey, w.caKey)
	if err != nil {
		t.Fatal(err)
	}
	w.ca, _ = x509.ParseCertificate(der)
	w.caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(w.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	if w.proxy, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	go http.Serve(w.proxy, http.HandlerFunc(w.connect))
	return w
}

func (w *world) connect(rw http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.Host)
	handlers := map[string]http.HandlerFunc{
		"id.twitch.tv": w.auth, "api.twitch.tv": w.api, "eventsub.wss.twitch.tv": w.socket,
	}
	h, ok := handlers[host]
	if r.Method != http.MethodConnect || !ok {
		w.mu.Lock()
		w.strangers = append(w.strangers, r.Host)
		w.mu.Unlock()
		http.Error(rw, "not Twitch", http.StatusBadGateway)
		return
	}
	conn, _, err := rw.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	fmt.Fprint(conn, "HTTP/1.1 200 OK\r\n\r\n")
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, _ := x509.CreateCertificate(rand.Reader, leaf, w.ca, &key.PublicKey, w.caKey)
	tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	go http.Serve(&oneConn{conn: tlsConn, done: make(chan struct{})}, h)
}

type oneConn struct {
	conn net.Conn
	once sync.Once
	done chan struct{}
}

func (o *oneConn) Accept() (c net.Conn, err error) {
	o.once.Do(func() { c = o.conn })
	if c == nil {
		<-o.done
		err = net.ErrClosed
	}
	return c, err
}
func (o *oneConn) Close() error   { return nil }
func (o *oneConn) Addr() net.Addr { return o.conn.LocalAddr() }

func answer(rw http.ResponseWriter, status int, body any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(body)
}

func refuse(status int, message string) func(http.ResponseWriter, *http.Request) bool {
	return func(rw http.ResponseWriter, _ *http.Request) bool {
		answer(rw, status, map[string]any{"error": http.StatusText(status), "status": status, "message": message})
		return true
	}
}

func (w *world) hook(h *func(http.ResponseWriter, *http.Request) bool) func(http.ResponseWriter, *http.Request) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return *h
}

func (w *world) auth(rw http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "POST /oauth2/token":
		if h := w.hook(&w.onToken); h != nil && h(rw, r) {
			return
		}
		_ = r.ParseForm()
		w.mu.Lock()
		defer w.mu.Unlock()
		switch {
		case r.PostForm.Get("client_id") != clientID:
			answer(rw, 400, map[string]any{"status": 400, "message": "invalid client"})
		case r.PostForm.Get("client_secret") != clientSecret:
			answer(rw, 403, map[string]any{"status": 403, "message": "invalid client secret"})
		case r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != w.refresh:
			answer(rw, 400, map[string]any{"error": "Bad Request", "status": 400, "message": "Invalid refresh token"})
		default:
			w.issued++
			w.access = fmt.Sprintf("e2e-access-token-%d", w.issued)
			answer(rw, 200, map[string]any{"access_token": w.access, "refresh_token": w.refresh,
				"expires_in": w.expiresIn, "scope": w.scopes, "token_type": "bearer"})
		}
	case "GET /oauth2/validate":
		if h := w.hook(&w.onValidate); h != nil && h(rw, r) {
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.validates++
		if r.Header.Get("Authorization") != "OAuth "+w.access {
			answer(rw, 401, map[string]any{"status": 401, "message": "invalid access token"})
			return
		}
		answer(rw, 200, map[string]any{"client_id": clientID, "login": "dotablazebot", "scopes": w.scopes, "user_id": w.userID, "expires_in": w.expiresIn})
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) api(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	ok := r.Header.Get("Authorization") == "Bearer "+w.access && r.Header.Get("Client-Id") == clientID
	w.mu.Unlock()
	if !ok {
		refuse(401, "Invalid OAuth token")(rw, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /helix/eventsub/subscriptions":
		w.mu.Lock()
		w.subscribes = append(w.subscribes, time.Now())
		w.mu.Unlock()
		if h := w.hook(&w.onSubscribe); h != nil && h(rw, r) {
			return
		}
		var body struct {
			Type, Version string
			Condition     map[string]string
			Transport     map[string]string
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.mu.Lock()
		_, known := w.sockets[body.Transport["session_id"]]
		w.mu.Unlock()
		if body.Type != "channel.chat.message" || body.Version != "1" || body.Condition["broadcaster_user_id"] != broadcaster ||
			body.Condition["user_id"] != botID || body.Transport["method"] != "websocket" || !known {
			refuse(400, "bad subscription")(rw, r)
			return
		}
		answer(rw, 202, map[string]any{"data": []any{map[string]any{"id": "sub", "status": "enabled"}}, "total": 1})
	case "POST /helix/chat/messages":
		if h := w.hook(&w.onChat); h != nil && h(rw, r) {
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["broadcaster_id"] != broadcaster || body["sender_id"] != botID || body["message"] == "" || len(body["message"]) > 500 {
			refuse(400, "bad message")(rw, r)
			return
		}
		w.mu.Lock()
		w.chats = append(w.chats, sent{time.Now(), body["message"], body["reply_parent_message_id"]})
		w.mu.Unlock()
		answer(rw, 200, map[string]any{"data": []any{map[string]any{"message_id": "m", "is_sent": true}}})
	case "POST /helix/clips":
		w.mu.Lock()
		w.clips++
		n := w.clips
		w.mu.Unlock()
		if h := w.hook(&w.onCreate); h != nil && h(rw, r) {
			return
		}
		if r.URL.Query().Get("broadcaster_id") != broadcaster {
			refuse(400, "bad broadcaster")(rw, r)
			return
		}
		answer(rw, 202, map[string]any{"data": []any{map[string]any{"id": fmt.Sprintf("Clip%d", n), "edit_url": "https://clips.twitch.tv/x/edit"}}})
	case "GET /helix/clips":
		if h := w.hook(&w.onGet); h != nil && h(rw, r) {
			return
		}
		w.mu.Lock()
		w.polls++
		data := []any{}
		if w.polls > w.readyAfter {
			data = append(data, map[string]any{"id": r.URL.Query().Get("id")})
		}
		w.mu.Unlock()
		answer(rw, 200, map[string]any{"data": data})
	default:
		http.NotFound(rw, r)
	}
}

func stamp(kind string, payload map[string]any) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"message_id": fmt.Sprint(time.Now().UnixNano()), "message_type": kind,
			"message_timestamp": time.Now().UTC().Format(time.RFC3339Nano)},
		"payload": payload,
	}
}

func (w *world) socket(rw http.ResponseWriter, r *http.Request) {
	if h := w.hook(&w.onSocket); h != nil && h(rw, r) {
		return
	}
	conn, err := w.upgrade.Upgrade(rw, r, nil)
	if err != nil {
		return
	}
	w.mu.Lock()
	w.dials++
	id := fmt.Sprintf("session-%d", w.dials)
	hold, quiet, every := w.hold, w.quiet, w.keepalive
	w.mu.Unlock()
	time.Sleep(hold)
	w.mu.Lock()
	w.sockets[id], w.latest = conn, id
	_ = conn.WriteJSON(stamp("session_welcome", map[string]any{"session": map[string]any{
		"id": id, "status": "connected", "keepalive_timeout_seconds": every, "reconnect_url": nil}}))
	w.mu.Unlock()
	go func() {
		for !quiet {
			time.Sleep(time.Duration(every) * time.Second * 9 / 10)
			if w.write(id, stamp("session_keepalive", map[string]any{})) != nil {
				return
			}
		}
	}()
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			conn.Close()
			return
		}
	}
}

func (w *world) write(id string, message any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sockets[id] == nil {
		return net.ErrClosed
	}
	return w.sockets[id].WriteJSON(message)
}

type line struct {
	id, chatter, login, text, source string
	badge                            string
	age                              time.Duration
}

func chatFrame(l line) map[string]any {
	m := stamp("notification", map[string]any{
		"subscription": map[string]any{"id": "sub", "type": "channel.chat.message", "version": "1", "status": "enabled"},
		"event": map[string]any{
			"broadcaster_user_id": broadcaster, "chatter_user_id": l.chatter, "chatter_user_login": l.login, "chatter_user_name": l.login,
			"message_id": l.id, "message": map[string]any{"text": l.text, "fragments": []any{map[string]any{"type": "text", "text": l.text}}},
			"badges": []any{map[string]any{"set_id": l.badge, "id": "1", "info": ""}}, "source_broadcaster_user_id": nil,
		},
	})
	m["metadata"].(map[string]any)["subscription_type"] = "channel.chat.message"
	m["metadata"].(map[string]any)["message_timestamp"] = time.Now().Add(-l.age).UTC().Format(time.RFC3339Nano)
	if l.source != "" {
		m["payload"].(map[string]any)["event"].(map[string]any)["source_broadcaster_user_id"] = l.source
	}
	return m
}

func (w *world) say(l line) {
	w.t.Helper()
	w.mu.Lock()
	id := w.latest
	w.mu.Unlock()
	if err := w.write(id, chatFrame(l)); err != nil {
		w.t.Fatalf("could not deliver chat: %v", err)
	}
}

func (w *world) env(extra ...string) []string {
	return append([]string{
		"PORT=" + w.probe, "CLIP_COMMAND=" + command, "CLIP_ALLOW=everyone",
		"TWITCH_CLIENT_ID=" + clientID, "TWITCH_CLIENT_SECRET=" + clientSecret, "TWITCH_REFRESH_TOKEN=" + refreshToken, // gitleaks:allow, made up
		"TWITCH_BROADCASTER_ID=" + broadcaster, "TWITCH_BOT_ID=" + botID,
		"HTTPS_PROXY=http://" + w.proxy.Addr().String(), "SSL_CERT_FILE=" + w.caFile, "SSL_CERT_DIR=/nonexistent",
	}, extra...)
}

func (w *world) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (w *world) start(extra ...string) *world {
	w.t.Helper()
	w.probe = unusedPort(w.t)
	w.process = child(exec.Command(binary))
	w.process.Env = w.env(extra...)
	w.process.Stdout, w.process.Stderr = w, w
	if err := w.process.Start(); err != nil {
		w.t.Fatal(err)
	}
	go func() { _ = w.process.Wait(); close(w.exited) }()
	w.t.Cleanup(w.finish)
	return w
}

// finish stops the bot the way Kubernetes does and checks what holds in every
// scenario: a clean, quick exit, no secret in the log, no call to a stranger.
func (w *world) finish() {
	select {
	case <-w.exited:
		w.t.Error("the bot exited by itself")
	default:
		began := time.Now()
		_ = w.process.Process.Signal(syscall.SIGTERM)
		select {
		case <-w.exited:
			if code := w.process.ProcessState.ExitCode(); code != 0 {
				w.t.Errorf("exit code %d on SIGTERM", code)
			}
		case <-time.After(12 * time.Second):
			_ = w.process.Process.Kill()
			w.t.Errorf("still running %s after SIGTERM", time.Since(began))
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	log := w.out.String()
	for _, secret := range append(w.secrets, clientSecret, refreshToken, "e2e-access-token", "rotated-refresh") {
		if strings.Contains(log, secret) {
			w.t.Errorf("the log holds %q", secret)
		}
	}
	if len(w.strangers) > 0 {
		w.t.Errorf("the bot called %v", w.strangers)
	}
	if w.t.Failed() || testing.Verbose() {
		w.t.Logf("bot log:\n%s", log)
	}
}

func (w *world) status(path string) int {
	resp, err := http.Get("http://127.0.0.1:" + w.probe + path)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (w *world) until(what string, limit time.Duration, ok func() bool) {
	w.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	w.t.Fatalf("not within %s: %s", limit, what)
}

func (w *world) ready() { w.t.Helper(); w.until("reading chat", 10*time.Second, w.isReady) }

func (w *world) isReady() bool { return w.status("/readiness") == 200 }

func (w *world) logged(text string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(w.out.String(), text)
}

func (w *world) get(read func() int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return read()
}

func (w *world) replies() []sent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]sent(nil), w.chats...)
}

func (w *world) expectReply(text, replyTo string, limit time.Duration) {
	w.t.Helper()
	w.until(fmt.Sprintf("reply %q", text), limit, func() bool {
		for _, s := range w.replies() {
			if s.text == text && s.replyTo == replyTo {
				return true
			}
		}
		return false
	})
}

func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

// follow copies a helper's output to the test log and reports each line.
func follow(ctx context.Context, cmd *exec.Cmd, line func(string)) error {
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		for s := bufio.NewScanner(pipe); s.Scan() && ctx.Err() == nil; {
			line(s.Text())
		}
	}()
	return nil
}
