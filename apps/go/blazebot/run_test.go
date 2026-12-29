package main

import (
	"bytes"
	"cmp"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"libs/go/blazebot/config"
)

func TestMain(m *testing.M) {
	// The driver lets these override the URL, so a developer's shell could send
	// the migrations to a real server.
	for _, name := range []string{"PGHOSTADDR", "PGSERVICE"} {
		_ = os.Unsetenv(name)
	}
	os.Exit(m.Run())
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func startConfig(t *testing.T, databaseURL string) config.App {
	t.Helper()
	return config.App{
		Mode:              config.ModeLocal,
		APIPort:           freePort(t),
		BotToken:          "unused",
		WhitelistedGuilds: []string{"1"},
		DatabaseURL:       databaseURL,
		GuildConfigFile:   config.DefaultGuildConfigFile,
	}
}

func wantPortReleased(t *testing.T, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		t.Fatalf("the API port is still held: %v", err)
	}
	_ = ln.Close()
}

func TestRunComesOnlineAndShutsDownCleanly(t *testing.T) {
	for name, refuseCommands := range map[string]bool{
		"commands registered": false,
		// One guild refusing must not take the bot down everywhere else.
		"commands refused": true,
	} {
		t.Run(name, func(t *testing.T) {
			discord := newFakeDiscord(t, &fakeDiscord{refuseCommands: refuseCommands})
			t.Cleanup(pointDiscordAt(discord.url))
			db := newFakePostgres(t, "")
			cfg := startConfig(t, db.url())

			logs := &logBuffer{}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- run(ctx, cfg, slog.New(slog.NewTextHandler(logs, nil))) }()

			eventually(t, "the bot to be online", func() bool {
				select {
				case err := <-done:
					t.Fatalf("run returned early: %v\n%s", err, logs)
				default:
				}
				return strings.Contains(logs.String(), "blazebot online")
			})
			eventually(t, "readiness", func() bool {
				resp, err := http.Get("http://127.0.0.1:" + cfg.APIPort + "/readiness")
				if err != nil {
					return false
				}
				_ = resp.Body.Close()
				return resp.StatusCode == http.StatusOK
			})
			var registered bool
			for _, r := range discord.log() {
				registered = registered || strings.HasPrefix(r, "PUT /applications/42/guilds/1/commands ") && strings.Contains(r, `"ping"`)
			}
			if !registered {
				t.Fatalf("commands were not registered: %q", discord.log())
			}

			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("shutdown: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("run did not return after cancel")
			}
			select {
			case code := <-discord.closed:
				if code != 1000 {
					t.Fatalf("gateway closed with %d, want a normal closure", code)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the gateway connection was left open")
			}
			eventually(t, "database connections to close", func() bool { _, open := db.connections(); return open == 0 })
			wantPortReleased(t, cfg.APIPort)
		})
	}
}

func TestRunStartUpFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		discord   *fakeDiscord
		failOn    string
		guildFile string
		want      string
		// reaches is how far start-up may get.
		reachesDatabase, reachesDiscord bool
	}{
		"unreadable guild config": {
			guildFile: "missing.json",
			want:      "missing.json",
		},
		"failed migration": {
			failOn: "blazebot.message_cache (",
			want:   "migration 0002_audit",

			reachesDatabase: true,
		},
		"gateway refused": {
			discord: &fakeDiscord{refuseGateway: true},
			want:    "open discord gateway",

			reachesDatabase: true, reachesDiscord: true,
		},
		"no ready event": {
			discord: &fakeDiscord{firstEvent: "RESUMED"},
			want:    "did not send READY",

			reachesDatabase: true, reachesDiscord: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			discord := newFakeDiscord(t, cmp.Or(tc.discord, &fakeDiscord{}))
			t.Cleanup(pointDiscordAt(discord.url))
			db := newFakePostgres(t, tc.failOn)
			cfg := startConfig(t, db.url())
			if tc.guildFile != "" {
				cfg.GuildConfigFile = filepath.Join(t.TempDir(), tc.guildFile)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()

			err := run(ctx, cfg, quiet())

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error mentioning %q", err, tc.want)
			}
			if seen, _ := db.connections(); (seen > 0) != tc.reachesDatabase {
				t.Errorf("database connections: %d", seen)
			}
			if got := discord.log(); (len(got) > 0) != tc.reachesDiscord {
				t.Errorf("requests to Discord: %q", got)
			}
			eventually(t, "database connections to close", func() bool { _, open := db.connections(); return open == 0 })
			wantPortReleased(t, cfg.APIPort)
		})
	}
}

func TestRunFailsWhenThePortIsTaken(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	db := newFakePostgres(t, "")
	cfg := startConfig(t, db.url())
	_, cfg.APIPort, _ = net.SplitHostPort(ln.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	if err := run(ctx, cfg, quiet()); err == nil || !strings.Contains(err.Error(), "api listen") {
		t.Fatalf("err %v", err)
	}
	if seen, _ := db.connections(); seen != 0 {
		t.Fatal("start-up went on without probes")
	}
}

// TestMainProcess is not a test: it is the bot itself, for the tests that need
// a real process with its own environment, signals and exit code.
func TestMainProcess(t *testing.T) {
	args, ok := os.LookupEnv("BLAZEBOT_TEST_ARGS")
	if !ok {
		t.Skip("run by the tests below")
	}
	defer pointDiscordAt(os.Getenv("BLAZEBOT_TEST_DISCORD"))()
	os.Args = append([]string{"blazebot"}, strings.Fields(args)...)
	main()
}

func mainProcess(t *testing.T, args string, env ...string) (*exec.Cmd, *logBuffer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainProcess$")
	// Nothing is inherited, so a developer's real settings cannot leak in.
	cmd.Env = append([]string{"BLAZEBOT_TEST_ARGS=" + args}, env...)
	out := &logBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd, out
}

func TestMainExitCodes(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer healthy.Close()
	u, _ := url.Parse(healthy.URL)

	for name, tc := range map[string]struct {
		args string
		env  []string
		code int
		want string
	}{
		"no settings": {code: 1, want: "DISCORD_BOT_TOKEN is required"},
		"start-up failure": {
			env: []string{"MODE=production", "DISCORD_BOT_TOKEN=unused", "API_PORT=" + freePort(t),
				"DATABASE_URL=postgres://u:p@127.0.0.1:" + freePort(t) + "/x?sslmode=disable"},
			code: 1, want: "blazebot stopped",
		},
		// The probe runs in the container without the bot's other settings.
		"healthy":   {args: "healthcheck", env: []string{"API_PORT=" + u.Port()}, code: 0},
		"unhealthy": {args: "healthcheck", env: []string{"API_PORT=" + freePort(t)}, code: 1},
		"import without settings": {
			args: "import-mee6 --source-guild 1 --target-guild 2",
			code: 1, want: "import-mee6: DISCORD_BOT_TOKEN is required",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cmd, out := mainProcess(t, tc.args, tc.env...)
			_ = cmd.Run()
			if got := cmd.ProcessState.ExitCode(); got != tc.code || !strings.Contains(out.String(), tc.want) {
				t.Fatalf("exit %d, want %d with %q:\n%s", got, tc.code, tc.want, out)
			}
		})
	}
}

// Kubernetes stops the bot with SIGTERM; it must exit successfully.
func TestSIGTERMStopsTheBot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot send SIGTERM")
	}
	discord := newFakeDiscord(t, &fakeDiscord{})
	db := newFakePostgres(t, "")
	cmd, out := mainProcess(t, "",
		"BLAZEBOT_TEST_DISCORD="+discord.url, "MODE=production", "DISCORD_BOT_TOKEN=unused",
		"API_PORT="+freePort(t), "DATABASE_URL="+db.url())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the bot to be online", func() bool { return strings.Contains(out.String(), "blazebot online") })
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if !strings.Contains(out.String(), "blazebot shutting down") {
		t.Fatalf("killed without shutting down:\n%s", out)
	}
}
