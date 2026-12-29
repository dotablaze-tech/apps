package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// record is a log shared between a fake server and the test reading it.
type record struct {
	mu    sync.Mutex
	lines []string
}

func (r *record) add(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
}

func (r *record) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.lines)
}

func (r *record) has(parts ...string) bool {
	return slices.ContainsFunc(r.all(), func(line string) bool {
		return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) })
	})
}

// fakePostgres answers the ping and refuses every statement, which is enough to
// see the bot start and which handler each event reached.
type fakePostgres struct {
	port string
	// seen holds each connection's start-up parameters and each statement.
	seen record
}

func newFakePostgres(t *testing.T) *fakePostgres {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &fakePostgres{}
	_, p.port, _ = net.SplitHostPort(ln.Addr().String())
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *fakePostgres) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	read := func(n uint32) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c, b); err != nil {
			return nil
		}
		return b
	}
	send := func(kind byte, body string) {
		msg := binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)+4))
		_, _ = c.Write(append(msg, body...))
	}
	head := read(4)
	if head == nil {
		return
	}
	p.seen.add(string(read(binary.BigEndian.Uint32(head) - 4)))
	send('R', "\x00\x00\x00\x00")
	send('Z', "I")

	skipping := false
	for {
		h := read(5)
		if h == nil {
			return
		}
		body := read(binary.BigEndian.Uint32(h[1:]) - 4)
		if body == nil {
			return
		}
		if h[0] == 'X' {
			p.seen.add("terminate")
			return
		}
		switch {
		case h[0] == 'Q' && string(body) == ";\x00":
			send('I', "")
			send('Z', "I")
		case h[0] == 'Q' || h[0] == 'P':
			p.seen.add(string(body))
			send('E', "SERROR\x00C42601\x00Mrefused by the test\x00\x00")
			if skipping = h[0] == 'P'; !skipping {
				send('Z', "I")
			}
		case h[0] == 'S' && skipping:
			skipping = false
			send('Z', "I")
		}
	}
}

// fakeDiscord serves the REST calls and the gateway websocket on loopback.
type fakeDiscord struct {
	url string
	// refuse is a path fragment answered with 403.
	refuse string
	// events are dispatched after READY, as `"t":...,"d":...` members.
	events []string
	// requests lists "METHOD path body", plus the identify and close frames.
	requests record
}

func newFakeDiscord(t *testing.T, f *fakeDiscord) *fakeDiscord {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeDiscord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/ws") {
		f.gateway(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.requests.add(r.Method + " " + r.URL.Path + " " + string(body))
	w.Header().Set("Content-Type", "application/json")
	switch {
	case f.refuse != "" && strings.Contains(r.URL.Path, f.refuse):
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "{}")
	case strings.HasSuffix(r.URL.Path, "/gateway"):
		_ = json.NewEncoder(w).Encode(map[string]string{"url": "ws" + strings.TrimPrefix(f.url, "http") + "/ws"})
	default:
		_, _ = io.WriteString(w, "{}")
	}
}

func (f *fakeDiscord) gateway(w http.ResponseWriter, r *http.Request) {
	c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.Close() }()
	write := func(s string) { _ = c.WriteMessage(websocket.TextMessage, []byte(s)) }
	write(`{"op":10,"d":{"heartbeat_interval":45000}}`)
	_, identify, err := c.ReadMessage()
	if err != nil {
		return
	}
	f.requests.add("identify " + string(identify))
	write(`{"op":0,"s":1,"t":"READY","d":{"v":9,"session_id":"s","user":{"id":"42"},"guilds":[]}}`)
	for _, event := range f.events {
		write(`{"op":0,"s":2,` + event + `}`)
	}
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				f.requests.add("closed normally")
			}
			return
		}
		if strings.Contains(string(msg), `"op":1,`) {
			write(`{"op":11}`)
		}
	}
}

// onlyFake sends Discord's REST calls to the fake and stops anything else from
// leaving loopback.
type onlyFake struct {
	fake *url.URL
	next http.RoundTripper
}

func (o onlyFake) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "discord.com" && o.fake.Host != "" {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = o.fake.Scheme, o.fake.Host, ""
	}
	if r.URL.Hostname() != "127.0.0.1" {
		return nil, &net.AddrError{Err: "test tried to leave loopback", Addr: r.URL.Host}
	}
	return o.next.RoundTrip(r)
}
