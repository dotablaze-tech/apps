package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
)

// fakePostgres speaks enough of the wire protocol for the bot to start: every
// statement succeeds with no rows unless it contains failOn.
type fakePostgres struct {
	failOn string

	ln   net.Listener
	mu   sync.Mutex
	seen int
	open int
}

func newFakePostgres(t *testing.T, failOn string) *fakePostgres {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &fakePostgres{failOn: failOn, ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p.count(1)
			go func() {
				defer func() { _ = c.Close(); p.count(-1) }()
				p.serve(c)
			}()
		}
	}()
	return p
}

func (p *fakePostgres) url() string {
	return "postgres://u:p@" + p.ln.Addr().String() + "/x?sslmode=disable"
}

func (p *fakePostgres) count(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open += n
	if n > 0 {
		p.seen++
	}
}

func (p *fakePostgres) connections() (seen, open int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen, p.open
}

var placeholder = regexp.MustCompile(`\$(\d+)`)

func (p *fakePostgres) serve(c net.Conn) {
	read := func(n int) []byte {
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
	if head == nil || read(int(binary.BigEndian.Uint32(head))-4) == nil {
		return
	}
	send('R', "\x00\x00\x00\x00")
	status := "I"
	send('Z', status)

	params, skipping := 0, false
	fail := func() { send('E', "SERROR\x00C42601\x00Mrefused by the test\x00\x00") }
	refused := func(q string) bool { return p.failOn != "" && strings.Contains(q, p.failOn) }
	for {
		h := read(5)
		if h == nil {
			return
		}
		body := read(int(binary.BigEndian.Uint32(h[1:])) - 4)
		if body == nil {
			return
		}
		if skipping && h[0] != 'S' {
			continue
		}
		switch h[0] {
		case 'Q':
			q := strings.TrimRight(string(body), "\x00")
			switch {
			case refused(q):
				fail()
			case strings.HasPrefix(q, "BEGIN"):
				status = "T"
				send('C', "BEGIN\x00")
			case q == "COMMIT" || q == "ROLLBACK":
				status = "I"
				send('C', q+"\x00")
			case strings.Contains(q, "to_regclass"):
				// One boolean column holding false: nothing is migrated yet.
				send('T', "\x00\x01tracked\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x10\x00\x01\xff\xff\xff\xff\x00\x00")
				send('D', "\x00\x01\x00\x00\x00\x01f")
				send('C', "SELECT 1\x00")
			case q == ";":
				send('I', "")
			default:
				send('C', "SELECT 0\x00")
			}
			send('Z', status)
		case 'P':
			q := strings.Split(string(body), "\x00")[1]
			params = 0
			for _, m := range placeholder.FindAllStringSubmatch(q, -1) {
				n, _ := strconv.Atoi(m[1])
				params = max(params, n)
			}
			if refused(q) {
				fail()
				skipping = true
				continue
			}
			send('1', "")
		case 'D':
			if body[0] == 'S' {
				d := binary.BigEndian.AppendUint16(nil, uint16(params))
				send('t', string(append(d, make([]byte, 4*params)...)))
			}
			send('n', "")
		case 'B':
			send('2', "")
		case 'E':
			send('C', "SELECT 0\x00")
		case 'S':
			skipping = false
			send('Z', status)
		case 'X':
			return
		}
	}
}

// fakeDiscord serves the gateway lookup, the websocket and command
// registration on loopback.
type fakeDiscord struct {
	refuseGateway  bool
	refuseCommands bool
	firstEvent     string // defaults to READY

	url string
	mu  sync.Mutex
	// requests lists "METHOD path body" for everything but the websocket.
	requests []string
	closed   chan int // websocket close codes
}

func newFakeDiscord(t *testing.T, f *fakeDiscord) *fakeDiscord {
	t.Helper()
	f.closed = make(chan int, 1)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeDiscord) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeDiscord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/ws") {
		f.gateway(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path+" "+string(body))
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/gateway" && !f.refuseGateway:
		_ = json.NewEncoder(w).Encode(map[string]string{"url": "ws" + strings.TrimPrefix(f.url, "http") + "/ws"})
	case strings.HasPrefix(r.URL.Path, "/applications/") && !f.refuseCommands:
		_, _ = io.WriteString(w, "[]")
	default:
		w.WriteHeader(http.StatusForbidden)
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
	if _, _, err := c.ReadMessage(); err != nil { // identify
		return
	}
	event := f.firstEvent
	if event == "" {
		event = "READY"
	}
	write(`{"op":0,"s":1,"t":"` + event + `","d":{"v":9,"session_id":"s","user":{"id":"42"},"guilds":[]}}`)
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			code := 0
			if ce, ok := err.(*websocket.CloseError); ok {
				code = ce.Code
			}
			select {
			case f.closed <- code:
			default:
			}
			return
		}
		if strings.Contains(string(msg), `"op":1,`) {
			write(`{"op":11}`)
		}
	}
}

type loopbackOnly struct{ next http.RoundTripper }

func (l loopbackOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() != "127.0.0.1" {
		return nil, &net.AddrError{Err: "test tried to leave loopback", Addr: r.URL.Host}
	}
	return l.next.RoundTrip(r)
}

// pointDiscordAt sends discordgo to the fake and returns a function undoing it.
func pointDiscordAt(url string) (restore func()) {
	gateway, apps, transport := discordgo.EndpointGateway, discordgo.EndpointApplications, http.DefaultTransport
	discordgo.EndpointGateway = url + "/gateway"
	discordgo.EndpointApplications = url + "/applications"
	http.DefaultTransport = loopbackOnly{transport}
	return func() {
		discordgo.EndpointGateway, discordgo.EndpointApplications, http.DefaultTransport = gateway, apps, transport
	}
}
