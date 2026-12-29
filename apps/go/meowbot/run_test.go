package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// The driver lets these override the connection string, so a developer's
	// shell could send these tests to a real server.
	for _, name := range []string{"PGHOSTADDR", "PGSERVICE"} {
		_ = os.Unsetenv(name)
	}
	os.Exit(m.Run())
}

// TestMainProcess is not a test: it is the bot itself, for the tests that need
// a real process with its own environment, signals and exit code.
func TestMainProcess(t *testing.T) {
	args, ok := os.LookupEnv("MEOWBOT_TEST_ARGS")
	if !ok {
		t.Skip("run by the tests below")
	}
	fake, err := url.Parse(os.Getenv("MEOWBOT_TEST_DISCORD"))
	if err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport = onlyFake{fake, http.DefaultTransport}
	os.Args = append([]string{"meowbot"}, strings.Fields(args)...)
	// Until the bot registers its own handler SIGTERM would kill the process,
	// and nothing says when that has happened.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM)
	main()
}

type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

func mainProcess(t *testing.T, args string, env ...string) (*exec.Cmd, *output) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainProcess$")
	// Nothing is inherited, so a developer's real settings cannot leak in.
	cmd.Env = append([]string{"MEOWBOT_TEST_ARGS=" + args}, env...)
	out := &output{}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd, out
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func botEnv(t *testing.T, discordURL, databasePort string, extra ...string) []string {
	t.Helper()
	return append([]string{
		"MEOWBOT_TEST_DISCORD=" + discordURL, "DISCORD_BOT_TOKEN=unused", "API_PORT=" + freePort(t),
		// Its value is unused beyond being set; the parts make up the address.
		"DATABASE_URL=set", "DATABASE_USER=meower", "DATABASE_PASSWORD=unused",
		"DATABASE_HOST=127.0.0.1", "DATABASE_PORT=" + databasePort, "DATABASE_NAME=meows",
		"PGSSLMODE=disable",
	}, extra...)
}

func eventually(t *testing.T, what string, out *output, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s:\n%s", what, out)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBotServesEventsAndStopsOnSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot send SIGTERM")
	}
	discord := newFakeDiscord(t, &fakeDiscord{events: []string{
		`"t":"MESSAGE_CREATE","d":{"id":"m","guild_id":"1","channel_id":"c","content":"meow","author":{"id":"u"}}`,
		`"t":"INTERACTION_CREATE","d":{"id":"slash","token":"tok","type":2,"guild_id":"1","member":{"user":{"id":"u"}},"data":{"name":"count"}}`,
		`"t":"INTERACTION_CREATE","d":{"id":"button","token":"tok","type":3,"guild_id":"1","member":{"user":{"id":"u"}},"data":{"custom_id":"lb_next:1:guild:total","component_type":2}}`,
	}})
	database := newFakePostgres(t)
	env := botEnv(t, discord.url, database.port)
	cmd, out := mainProcess(t, "", env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the bot to be online", out, func() bool { return strings.Contains(out.String(), "Meow bot is online!") })

	for what, ok := range map[string]func() bool{
		"the message handler": func() bool { return database.seen.has("FROM guild_channels") },
		"the command handler": func() bool {
			return discord.requests.has("/interactions/slash/tok/callback", "Failed to Fetch Streak")
		},
		"the button handler": func() bool {
			return discord.requests.has("/interactions/button/tok/callback", "load that page")
		},
	} {
		eventually(t, what, out, ok)
	}
	if !database.seen.has("user\x00meower\x00", "database\x00meows\x00") {
		t.Errorf("the database settings were not used: %q", database.seen.all())
	}
	// Guild messages and their content, which counting meows needs.
	if !discord.requests.has("identify ", `"intents":33280`) {
		t.Errorf("intents: %q", discord.requests.all())
	}
	for _, name := range []string{"count", "highscore", "stats", "setup", "leaderboard"} {
		if !discord.requests.has("POST /api/v9/applications/42/commands ", `"name":"`+name+`"`) {
			t.Errorf("/%s was not registered", name)
		}
	}
	for _, setting := range env {
		if port, ok := strings.CutPrefix(setting, "API_PORT="); ok {
			eventually(t, "readiness", out, func() bool {
				resp, err := http.Get("http://127.0.0.1:" + port + "/readiness")
				if err != nil {
					return false
				}
				defer func() { _ = resp.Body.Close() }()
				var body output
				_, _ = body.b.ReadFrom(resp.Body)
				return strings.Contains(body.String(), `"status":"ready"`)
			})
		}
	}

	if database.seen.has("terminate") {
		t.Fatalf("a database connection was closed early:\n%s", out)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	// Resent because a signal that arrives before the bot listens is dropped.
	resend := time.NewTicker(50 * time.Millisecond)
	defer resend.Stop()
	for running := true; running; {
		select {
		case err := <-exited:
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			running = false
		case <-resend.C:
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Fatal(err)
			}
		}
	}
	if !strings.Contains(out.String(), "shut down gracefully") {
		t.Fatalf("killed without shutting down:\n%s", out)
	}
	// Exiting only drops the socket; the driver says goodbye when it is closed.
	eventually(t, "the database to be closed", out, func() bool { return database.seen.has("terminate") })
	eventually(t, "the gateway to be closed", out, func() bool { return discord.requests.has("closed normally") })
}

func TestStartUpFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse     string
		env        []string // overrides the working settings
		noDatabase bool
		want       string
		// How far start-up may get.
		reachesDatabase, reachesDiscord bool
	}{
		"no token":             {env: []string{"DISCORD_BOT_TOKEN="}, want: "DISCORD_BOT_TOKEN not set"},
		"database unreachable": {noDatabase: true, want: "failed to ping DB"},
		"gateway refused":      {refuse: "/gateway", want: "Error while running bot", reachesDatabase: true, reachesDiscord: true},
		// Outside production, commands go to the listed servers only.
		"commands refused": {
			refuse: "/guilds/7/commands", env: []string{"MODE=local", "WHITELISTED_GUILDS=7"},
			want: "Failed to register command", reachesDatabase: true, reachesDiscord: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			discord := newFakeDiscord(t, &fakeDiscord{refuse: tc.refuse})
			database := newFakePostgres(t)
			port := database.port
			if tc.noDatabase {
				port = freePort(t)
			}
			// The last value of a repeated variable wins.
			cmd, out := mainProcess(t, "", botEnv(t, discord.url, port, tc.env...)...)

			_ = cmd.Run()

			if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("exit %d, want 1 with %q:\n%s", code, tc.want, out)
			}
			if got := database.seen.all(); (len(got) > 0) != tc.reachesDatabase {
				t.Errorf("database traffic: %q", got)
			}
			if got := discord.requests.all(); (len(got) > 0) != tc.reachesDiscord {
				t.Errorf("requests to Discord: %q", got)
			}
		})
	}
}

// The probe runs in the container without the bot's other settings.
func TestHealthcheckArgument(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer healthy.Close()
	u, _ := url.Parse(healthy.URL)

	for port, want := range map[string]int{u.Port(): 0, freePort(t): 1} {
		cmd, out := mainProcess(t, healthcheckArg, "API_PORT="+port)
		_ = cmd.Run()
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Errorf("exit %d, want %d:\n%s", got, want, out)
		}
	}
}
