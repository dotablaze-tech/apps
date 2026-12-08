package twitch

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
)

type memStore struct {
	mu      sync.Mutex
	rows    map[[2]string]record
	getErr  error
	saveErr error
	saves   int
}

func newMemStore() *memStore { return &memStore{rows: map[[2]string]record{}} }

func (s *memStore) Get(_ context.Context, guildID, broadcasterID string) (record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[[2]string{guildID, broadcasterID}], s.getErr
}

func (s *memStore) Save(_ context.Context, guildID string, r record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saves++
	s.rows[[2]string{guildID, r.BroadcasterID}] = r
	return nil
}

var creds = config.App{TwitchClientID: "client-id", TwitchClientSecret: "s3cret"}

const oneGuild = `{"guilds":{"1":{"twitch":{"subscriptions":[
	{"login":"Dotablaze","channel_id":"10","ping_role_id":"55","style":"full"}
]}}}}`

type harness struct {
	t     *testing.T
	m     *module
	gw    *bottest.Gateway
	api   *fakeTwitch
	store *memStore
}

// newModule points the module at the fake Twitch and an in-memory store.
func newModule(api *fakeTwitch, store *memStore) *module {
	m := New().(*module)
	m.tokenURL, m.apiURL = api.tokenURL(), api.apiURL()
	if store != nil {
		m.store = store
	}
	return m
}

func start(t *testing.T, guilds string, cfg config.App, api *fakeTwitch, store *memStore) *harness {
	t.Helper()
	m := newModule(api, store)
	gw := bottest.NewGatewayWith(t, bottest.Options{Cfg: cfg, GuildsJSON: guilds}, m)
	return &harness{t: t, m: m, gw: gw, api: api, store: store}
}

var _ bot.Runner = (*module)(nil)

func newHarness(t *testing.T) *harness {
	t.Helper()
	return start(t, oneGuild, creds, newFakeTwitch(t), newMemStore())
}

func (h *harness) poll() { h.m.poll(h.t.Context()) }

func (h *harness) sends() []bottest.Call { return h.gw.Discord.CallsTo("ChannelMessageSendComplex") }

func (h *harness) wantSends(n int) {
	h.t.Helper()
	if got := len(h.sends()); got != n {
		h.t.Fatalf("sends %d, want %d", got, n)
	}
}

func (h *harness) row() record { return h.store.rows[[2]string{"1", "id-dotablaze"}] }

func TestGoingLivePostsExactlyOnce(t *testing.T) {
	h := newHarness(t)
	h.poll()
	h.wantSends(0)

	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.poll()
	h.poll()

	h.wantSends(1)
	call := h.sends()[0]
	if call.Args[0] != "10" || !strings.Contains(call.Args[1].(*discordgo.MessageSend).Content, "<@&55>") {
		t.Fatalf("call %+v", call)
	}
	got := h.row()
	if !got.Live || got.BroadcasterID != "id-dotablaze" || got.Login != "dotablaze" || got.StreamID != "42" || got.ChannelID != "10" || got.MessageID != "fake-1" ||
		!got.StartedAt.Equal(time.Date(2026, 11, 29, 8, 38, 0, 0, time.UTC)) {
		t.Fatalf("row %+v", got)
	}
}

func TestRestartMidStreamStaysQuiet(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	restarted := start(t, oneGuild, creds, h.api, h.store)
	restarted.poll()

	restarted.wantSends(0)
}

func TestGoingOfflineMarksTheRowAndKeepsThePost(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()

	got := h.row()
	if got.Live || got.StreamID != "42" || got.MessageID != "fake-1" {
		t.Fatalf("row %+v", got)
	}
	if len(h.gw.Discord.Calls) != 1 {
		t.Fatalf("calls %+v", h.gw.Discord.Calls)
	}
}

// Editing the post is the only way the bot could lose its banner.
func TestThePostIsNeverEdited(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.set(func() {
		s := h.api.live["dotablaze"]
		s.ViewerCount, s.GameName = 900, "VALORANT"
		h.api.live["dotablaze"] = s
	})
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()

	if len(h.gw.Discord.Calls) != 1 || h.gw.Discord.Calls[0].Method != "ChannelMessageSendComplex" {
		t.Fatalf("calls %+v", h.gw.Discord.Calls)
	}
}

// refusesFiles answers uploads the way Discord does without Attach Files.
type refusesFiles struct{ bot.Discord }

func (d refusesFiles) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	msg, err := d.Discord.ChannelMessageSendComplex(channelID, data, options...)
	if len(data.Files) > 0 {
		return nil, &discordgo.RESTError{
			Request:  &http.Request{},
			Response: &http.Response{Status: "403 Forbidden", StatusCode: http.StatusForbidden},
		}
	}
	return msg, err
}

func TestARefusedBannerStillPostsTheAlert(t *testing.T) {
	h := newHarness(t)
	h.m.d.Discord = refusesFiles{h.m.d.Discord}
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.poll()

	h.wantSends(2)
	got := h.sends()[1].Args[1].(*discordgo.MessageSend)
	if len(got.Files) != 0 || got.Embeds[0].Image != nil || got.Embeds[0].Thumbnail == nil ||
		!strings.Contains(got.Content, "<@&55>") || len(got.Components) != 1 {
		t.Fatalf("send %+v", got)
	}
	if h.row().StreamID != "42" {
		t.Fatalf("row %+v", h.row())
	}
}

// The state follows the account, so renaming it mid-stream posts nothing new.
func TestARenamedAccountKeepsItsState(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	const renamed = `{"guilds":{"1":{"twitch":{"subscriptions":[{"login":"newname","channel_id":"10"}]}}}}`
	h.api.goLive("newname", "NewName", "42")
	h.api.set(func() { h.api.users["newname"] = user{ID: "id-dotablaze", DisplayName: "NewName"} })
	after := start(t, renamed, creds, h.api, h.store)
	after.poll()

	after.wantSends(0)
	if got := h.row(); got.Login != "newname" || !got.Live || len(h.store.rows) != 1 {
		t.Fatalf("rows %+v", h.store.rows)
	}
}

// A post that could not be saved still has to survive going offline.
func TestUnsavedPostSurvivesGoingOffline(t *testing.T) {
	h := newHarness(t)
	h.store.saveErr = errors.New("db down")
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()
	h.store.saveErr = nil
	h.poll()

	if got := h.row(); got.StreamID != "42" || got.Live {
		t.Fatalf("row %+v", got)
	}
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.wantSends(1)
}

// Helix sometimes drops a running stream from one response.
func TestSameStreamReturningAfterABlipDoesNotRepost(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	h.wantSends(1)
	if !h.row().Live {
		t.Fatalf("row %+v", h.row())
	}
}

func TestANewStreamAfterTheResumeWindowPostsAgain(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()
	h.gw.Advance(16 * time.Minute)
	h.api.goLive("dotablaze", "Dotablaze", "43")
	h.poll()
	h.wantSends(2)

	// A restart can be missed entirely between two polls.
	h.gw.Advance(time.Hour)
	h.api.goLive("dotablaze", "Dotablaze", "44")
	h.poll()
	h.wantSends(3)
	if h.row().StreamID != "44" || h.row().MessageID != "fake-3" {
		t.Fatalf("row %+v", h.row())
	}
}

func TestANewStreamIDWithinFifteenMinutesIsTheSameSession(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.gw.Advance(30 * time.Minute)
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()
	h.gw.Advance(14 * time.Minute)
	h.api.goLive("dotablaze", "Dotablaze", "43")
	h.poll()

	h.wantSends(1)
	if got := h.row(); !got.Live || got.StreamID != "43" || got.MessageID != "fake-1" {
		t.Fatalf("row %+v", got)
	}

	h.poll()
	h.wantSends(1)
}

func TestALiveStreamRefreshesItsLastSeenTimeEveryFewMinutes(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	for range 4 {
		h.gw.Advance(time.Minute)
		h.poll()
	}
	if h.store.saves != 1 {
		t.Fatalf("saved %d times in the first four minutes", h.store.saves)
	}
	h.gw.Advance(time.Minute)
	h.poll()
	if h.store.saves != 2 || !h.row().LastSeen.Equal(h.gw.Now()) {
		t.Fatalf("saves %d, row %+v", h.store.saves, h.row())
	}
}

func TestAStreamRestartedBetweenTwoPollsIsTheSameSession(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.gw.Advance(time.Minute)
	h.api.goLive("dotablaze", "Dotablaze", "43")
	h.poll()

	h.wantSends(1)
	if h.row().StreamID != "43" {
		t.Fatalf("row %+v", h.row())
	}
}

func TestTheResumeWindowRunsFromTheLastTimeTheStreamWasSeen(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	for range 4 {
		h.gw.Advance(10 * time.Minute)
		h.poll()
	}
	h.api.goOffline("dotablaze")
	h.gw.Advance(10 * time.Minute)
	h.poll()
	h.gw.Advance(10 * time.Minute)
	h.api.goLive("dotablaze", "Dotablaze", "43")
	h.poll()

	h.wantSends(2)
}

func TestARestartInsideTheResumeWindowStaysQuiet(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.api.goOffline("dotablaze")
	h.poll()

	restarted := start(t, oneGuild, creds, h.api, h.store)
	restarted.gw.Advance(5 * time.Minute)
	h.api.goLive("dotablaze", "Dotablaze", "43")
	restarted.poll()

	restarted.wantSends(0)
	if got := h.row(); !got.Live || got.StreamID != "43" {
		t.Fatalf("row %+v", got)
	}
}

func TestHelixErrorDoesNotChangeState(t *testing.T) {
	h := newHarness(t)
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	before := h.row()

	h.api.set(func() { h.api.streamsStatus = http.StatusInternalServerError })
	h.poll()
	if h.row() != before {
		t.Fatalf("row %+v, want %+v", h.row(), before)
	}

	h.api.set(func() { h.api.streamsStatus = 0 })
	h.poll()
	h.wantSends(1)
}

func TestFailedPostIsRetried(t *testing.T) {
	h := newHarness(t)
	h.gw.Discord.Errs = map[string]error{"ChannelMessageSendComplex": errors.New("missing access")}
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	if h.row() != (record{}) {
		t.Fatalf("row %+v", h.row())
	}

	h.gw.Discord.Errs = nil
	h.gw.Discord.Reset()
	h.poll()
	h.poll()
	h.wantSends(1)
	if h.row().StreamID != "42" {
		t.Fatalf("row %+v", h.row())
	}
}

func TestFailedSaveDoesNotRepostEveryPoll(t *testing.T) {
	h := newHarness(t)
	h.store.saveErr = errors.New("db down")
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.poll()
	h.wantSends(1)

	h.store.saveErr = nil
	h.poll()
	h.wantSends(1)
	if got := h.row(); got.StreamID != "42" || got.MessageID != "fake-1" || !got.Live {
		t.Fatalf("row %+v", got)
	}
}

// onLog calls fn for every log record.
type onLog struct {
	slog.Handler
	fn func(message string)
}

func (h onLog) Handle(_ context.Context, r slog.Record) error {
	h.fn(r.Message)
	return nil
}

func (onLog) Enabled(context.Context, slog.Level) bool { return true }

func (h onLog) WithAttrs([]slog.Attr) slog.Handler { return h }

// Anything done between the send and the save widens the window in which a
// crash posts the stream twice.
func TestThePostIsSavedBeforeAnythingElse(t *testing.T) {
	h := newHarness(t)
	saved, logged := "", false
	h.m.d.Log = slog.New(onLog{slog.DiscardHandler, func(message string) {
		if message == "posted go-live alert" {
			saved, logged = h.row().StreamID, true
		}
	}})
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	if !logged || saved != "42" {
		t.Fatalf("logged %v with saved stream %q", logged, saved)
	}
}

// Delivery is at least once: a send that reports failure is sent again, even
// though Discord may have accepted it.
func TestATimedOutSendIsSentAgain(t *testing.T) {
	h := newHarness(t)
	h.gw.Discord.Errs = map[string]error{"ChannelMessageSendComplex": context.DeadlineExceeded}
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.gw.Discord.Errs = nil
	h.poll()

	h.wantSends(2)
}

// Without the stored row there is no telling whether this stream was posted.
func TestUnreadableStateSkipsThePost(t *testing.T) {
	h := newHarness(t)
	h.store.getErr = errors.New("db down")
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	h.wantSends(0)
}

func TestLoginsAreSharedAcrossGuilds(t *testing.T) {
	const two = `{"guilds":{
		"1":{"twitch":{"subscriptions":[{"login":"dotablaze","channel_id":"10"}]}},
		"2":{"twitch":{"subscriptions":[
			{"login":"dotablaze","channel_id":"20","style":"compact"},
			{"login":"imnoura","channel_id":"21","style":"compact"}]}}
	}}`
	api := newFakeTwitch(t)
	api.users["dotablaze"] = user{DisplayName: "Dotablaze"}
	h := start(t, two, creds, api, newMemStore())
	api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	if len(api.streamCalls) != 1 || !slices.Equal(api.streamCalls[0]["user_login"], []string{"dotablaze", "imnoura"}) {
		t.Fatalf("stream calls %v", api.streamCalls)
	}
	h.poll()
	// One lookup per login, however many guilds and polls use it.
	if len(api.userCalls) != 2 {
		t.Fatalf("user calls %v", api.userCalls)
	}
	h.wantSends(2)
	var channels []string
	for _, c := range h.sends() {
		channels = append(channels, c.Args[0].(string))
	}
	slices.Sort(channels)
	if !slices.Equal(channels, []string{"10", "20"}) {
		t.Fatalf("channels %v", channels)
	}
	// A subscription with no style is the full one.
	for _, c := range h.sends() {
		full := len(c.Args[1].(*discordgo.MessageSend).Embeds) == 1
		if full != (c.Args[0] == "10") {
			t.Fatalf("wrong style in channel %v", c.Args[0])
		}
	}
}

// State is keyed on the account id, so without it nothing can be decided.
func TestFailedUserLookupChangesNothingAndIsRetried(t *testing.T) {
	h := newHarness(t)
	h.api.set(func() { h.api.usersStatus = http.StatusInternalServerError })
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()
	h.wantSends(0)
	if len(h.store.rows) != 0 {
		t.Fatalf("rows %+v", h.store.rows)
	}

	h.api.set(func() { h.api.usersStatus = 0 })
	h.poll()
	h.wantSends(1)
}

func TestAnUnknownLoginCostsOneLookupAndOneWarningPerHour(t *testing.T) {
	h := newHarness(t)
	warnings := 0
	h.m.d.Log = slog.New(onLog{slog.DiscardHandler, func(message string) {
		if strings.Contains(message, "does not know") {
			warnings++
		}
	}})
	h.api.set(func() { h.api.unknown["dotablaze"] = true })
	for range 5 {
		h.poll()
	}
	if len(h.api.userCalls) != 1 || warnings != 1 {
		t.Fatalf("lookups %d, warnings %d", len(h.api.userCalls), warnings)
	}

	h.gw.Advance(time.Hour)
	h.poll()
	if len(h.api.userCalls) != 2 || warnings != 1 {
		t.Fatalf("lookups %d, warnings %d", len(h.api.userCalls), warnings)
	}

	h.api.set(func() { h.api.unknown["dotablaze"] = false })
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.gw.Advance(time.Hour)
	h.poll()
	h.wantSends(1)
}

func TestGuildsOutsideTheAllowlistAreNotPolled(t *testing.T) {
	cfg := creds
	cfg.WhitelistedGuilds = []string{"2"}
	h := start(t, oneGuild, cfg, newFakeTwitch(t), newMemStore())
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	h.wantSends(0)
	if len(h.api.streamCalls) != 0 || h.api.tokens != 0 {
		t.Fatalf("calls %v", h.api.streamCalls)
	}
}

// One bad login makes Helix reject the whole batch.
func TestInvalidSubscriptionsAreSkipped(t *testing.T) {
	const guilds = `{"guilds":{"1":{"twitch":{"subscriptions":[
		{"login":"not a login","channel_id":"10"},
		{"login":"","channel_id":"10"},
		{"login":"nochannel"},
		{"login":"badstyle","channel_id":"10","style":"loud"},
		{"login":"dotablaze","channel_id":"10"},
		{"login":"DotaBlaze","channel_id":"11"}
	]}}}}`
	h := start(t, guilds, creds, newFakeTwitch(t), newMemStore())
	h.api.goLive("dotablaze", "Dotablaze", "42")
	h.poll()

	if !slices.Equal(h.api.streamCalls[0]["user_login"], []string{"dotablaze"}) {
		t.Fatalf("logins %v", h.api.streamCalls[0]["user_login"])
	}
	h.wantSends(1)
	if h.sends()[0].Args[0] != "10" {
		t.Fatalf("channel %v", h.sends()[0].Args[0])
	}
}

func TestAPingRoleOnACompactSubscriptionWarnsAtInit(t *testing.T) {
	const guilds = `{"guilds":{"1":{"twitch":{"subscriptions":[
		{"login":"compactping","channel_id":"10","ping_role_id":"55","style":"compact"},
		{"login":"compactquiet","channel_id":"10","style":"compact"},
		{"login":"fullping","channel_id":"10","ping_role_id":"55"}
	]}}}}`
	var warned []string
	m := newModule(newFakeTwitch(t), newMemStore())
	log := slog.New(onLogAttrs{slog.DiscardHandler, func(r slog.Record) {
		if r.Level == slog.LevelWarn {
			r.Attrs(func(a slog.Attr) bool {
				if a.Key == "login" {
					warned = append(warned, a.Value.String())
				}
				return true
			})
		}
	}})
	cfgGuilds, err := config.ParseGuilds([]byte(guilds))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Init(bot.NewRouter(creds, log), bot.Deps{Cfg: creds, Guilds: cfgGuilds, Log: log, Now: time.Now}); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(warned, []string{"compactping"}) {
		t.Fatalf("warned about %v", warned)
	}
	if len(m.subs) != 3 {
		t.Fatalf("subscriptions %+v", m.subs)
	}
}

// onLogAttrs calls fn for every log record, attributes included.
type onLogAttrs struct {
	slog.Handler
	fn func(r slog.Record)
}

func (h onLogAttrs) Handle(_ context.Context, r slog.Record) error {
	h.fn(r)
	return nil
}

func (onLogAttrs) Enabled(context.Context, slog.Level) bool { return true }

func (h onLogAttrs) WithAttrs([]slog.Attr) slog.Handler { return h }

func TestMissingCredentialsDisableTheModuleWithOneWarning(t *testing.T) {
	var logs bytes.Buffer
	api := newFakeTwitch(t)
	guilds, err := config.ParseGuilds([]byte(oneGuild))
	if err != nil {
		t.Fatal(err)
	}
	m := newModule(api, nil)
	log := slog.New(slog.NewTextHandler(&logs, nil))
	if err := m.Init(bot.NewRouter(config.App{}, log), bot.Deps{Guilds: guilds, Log: log, Now: time.Now}); err != nil {
		t.Fatal(err)
	}

	if err := m.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("warnings %d:\n%s", n, logs.String())
	}
	if len(api.tokenForms) != 0 {
		t.Fatal("called Twitch while disabled")
	}
}

func TestRunPollsAtOnceThenOnEveryTickUntilCancelled(t *testing.T) {
	api := newFakeTwitch(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	polls := 0
	api.onStreams = func() {
		if polls++; polls == 3 {
			cancel()
		}
	}
	m := newModule(api, newMemStore())
	m.interval = time.Millisecond
	bottest.NewGatewayWith(t, bottest.Options{Cfg: creds, GuildsJSON: oneGuild}, m)

	if err := m.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestNoSubscriptionsMeansNothingToRun(t *testing.T) {
	api := newFakeTwitch(t)
	h := start(t, `{"guilds":{"1":{}}}`, creds, api, newMemStore())

	if err := h.m.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if api.tokens != 0 {
		t.Fatal("called Twitch with nothing to watch")
	}
}
