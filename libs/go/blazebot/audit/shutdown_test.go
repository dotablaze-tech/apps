package audit

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

func cancelled(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// shutDown runs the module's loop as if the bot were already stopping.
func (h *harness) shutDown() {
	h.t.Helper()
	if err := h.m.Run(cancelled(h.t)); err != nil {
		h.t.Fatal(err)
	}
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

func (h *harness) logs() *logBuffer {
	l := &logBuffer{}
	h.m.d.Log = slog.New(slog.NewTextHandler(l, nil))
	return l
}

func leave() *discordgo.GuildMemberRemove {
	return &discordgo.GuildMemberRemove{Member: &discordgo.Member{GuildID: guildID, User: user()}}
}

// The gateway is still open while the module stops.
func TestNothingIsHeldOrQueuedAfterShutdown(t *testing.T) {
	h := newHarness(t)
	h.send("10", "kept")
	h.shutDown()
	logs := h.logs()
	h.gw.Send(leave())
	h.remove("10", chat)
	if n := len(h.timers.all); n != 0 {
		t.Fatalf("%d timers started after shutdown", n)
	}
	h.none()
	if got := strings.Count(logs.String(), "log entry dropped"); got != 2 {
		t.Fatalf("logged %d drops:\n%s", got, logs)
	}
	if got := h.store.ids(); len(got) != 1 {
		t.Fatalf("an unposted delete lost its row: %q", got)
	}
}

func TestShutdownWaitsForARunningTimer(t *testing.T) {
	h := newHarness(t)
	entered, release := make(chan struct{}), make(chan struct{})
	h.m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberKick, userID}, &waiter{
		done: func(*discordgo.AuditLogEntry) {
			close(entered)
			<-release
		},
	})
	go h.timers.expire()
	<-entered
	done := make(chan error, 1)
	go func() { done <- h.m.Run(cancelled(t)) }()
	select {
	case <-done:
		t.Error("Run returned while a timer callback was running")
		close(release)
		return
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStoreCallsSurviveACancelledContext(t *testing.T) {
	h := newHarness(t)
	ctx := cancelled(t)
	h.gw.Router.Dispatch(ctx, &discordgo.MessageCreate{Message: h.message("10", chat, "last words", user())})
	h.gw.Router.Dispatch(ctx, &discordgo.MessageDelete{
		Message: &discordgo.Message{ID: "10", GuildID: guildID, ChannelID: chat},
	})
	h.timers.expire()
	if d := h.post().Description; !strings.HasSuffix(d, "\nlast words") {
		t.Fatalf("got %q", d)
	}
}

func TestPanickingTimerIsRecovered(t *testing.T) {
	h := newHarness(t)
	logs := h.logs()
	h.m.audits.await(auditKey{guildID, discordgo.AuditLogActionMemberKick, userID}, &waiter{
		done: func(*discordgo.AuditLogEntry) { panic("boom") },
	})
	h.timers.expire()
	if !strings.Contains(logs.String(), "boom") {
		t.Fatalf("logs:\n%s", logs)
	}
}

type panicOnce struct {
	bot.Discord
	done atomic.Bool
}

func (p *panicOnce) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	if p.done.CompareAndSwap(false, true) {
		panic("boom")
	}
	return p.Discord.ChannelMessageSendComplex(channelID, data, options...)
}

func TestSenderSurvivesAPanic(t *testing.T) {
	h := newHarness(t)
	h.m.d.Discord = &panicOnce{Discord: h.gw.Discord}
	h.gw.Send(join(guildID, "5"))
	h.gw.Send(join(guildID, "6"))
	h.shutDown()
	if got := len(h.posts()); got != 1 {
		t.Fatalf("posted %d", got)
	}
}

// hangingDiscord never answers; a post ends only when its request context does.
type hangingDiscord struct{ bot.Discord }

func (hangingDiscord) ChannelMessageSendComplex(_ string, _ *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	req, err := http.NewRequest(http.MethodPost, "http://discord.invalid", nil)
	if err != nil {
		return nil, err
	}
	cfg := &discordgo.RequestConfig{Request: req}
	for _, o := range options {
		o(cfg)
	}
	<-cfg.Request.Context().Done()
	return nil, cfg.Request.Context().Err()
}

func TestShutdownGivesUpAtTheDeadlineAndCountsDrops(t *testing.T) {
	h := newHarness(t)
	h.m.d.Discord = hangingDiscord{h.gw.Discord}
	h.m.drainTimeout = 10 * time.Millisecond
	h.gw.Send(join(guildID, "5"))
	h.gw.Send(join(guildID, "6"))
	logs := h.logs()
	start := time.Now()
	h.shutDown()
	if took := time.Since(start); took >= callTimeout {
		t.Fatalf("shutdown took %s", took)
	}
	if !strings.Contains(logs.String(), "count=2") {
		t.Fatalf("logs:\n%s", logs)
	}
}
