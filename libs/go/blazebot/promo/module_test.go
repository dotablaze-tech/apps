package promo_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
	"libs/go/blazebot/promo"
)

const (
	guild   = "1"
	user    = "u"
	level5  = 1150
	enabled = `{"enabled":true,"channel_id":"promo","min_level":5}`
)

type xp struct {
	total int64
	err   error
}

func (x *xp) XP(context.Context, string, string) (int64, error) { return x.total, x.err }

type memoryStore struct {
	mu   sync.Mutex
	last time.Time
	out  bool
	err  error
}

func (s *memoryStore) Claim(_ context.Context, _, _ string, at time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || s.out || (!s.last.IsZero() && at.Sub(s.last) < 6*time.Hour) {
		return false, s.err
	}
	s.last = at
	return true, nil
}

func (s *memoryStore) Release(ctx context.Context, _, _ string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last.Equal(at) {
		s.last = time.Time{}
	}
	return nil
}

func (s *memoryStore) SetOptOut(_ context.Context, _, _ string, out bool) error {
	if s.err == nil {
		s.out = out
	}
	return s.err
}

type fixture struct {
	*bottest.Gateway
	t     *testing.T
	store *memoryStore
	xp    *xp
}

func setup(t *testing.T, section string) *fixture {
	t.Helper()
	f := &fixture{t: t, store: &memoryStore{}, xp: &xp{total: level5}}
	f.Gateway = bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"promo":` + section + `}}}`},
		promo.NewWith(promo.Options{Store: f.store, XP: f.xp}))
	return f
}

// ready is setup with the guild loaded and nobody live.
func ready(t *testing.T) *fixture {
	t.Helper()
	f := setup(t, enabled)
	f.Send(guildCreate(false))
	return f
}

func guildCreate(live bool) *discordgo.GuildCreate {
	g := &discordgo.Guild{ID: guild, Members: []*discordgo.Member{
		{User: &discordgo.User{ID: user, Username: "ada"}, JoinedAt: time.Unix(1, 0)},
		{User: &discordgo.User{ID: "robot", Username: "robot", Bot: true}, JoinedAt: time.Unix(1, 0)},
	}}
	// Discord always sends the list; without one the cache keeps the old one.
	g.Presences = []*discordgo.Presence{}
	if live {
		g.Presences = []*discordgo.Presence{&presence(user, "https://www.twitch.tv/ada").Presence}
	}
	return &discordgo.GuildCreate{Guild: g}
}

// presence mirrors the gateway: the user carries an ID and nothing else.
func presence(userID, url string) *discordgo.PresenceUpdate {
	p := discordgo.Presence{User: &discordgo.User{ID: userID}, Status: discordgo.StatusOnline}
	if url != "" {
		p.Activities = []*discordgo.Activity{{Type: discordgo.ActivityTypeStreaming, Name: "Twitch", URL: url, Details: "Winterfest"}}
	}
	return &discordgo.PresenceUpdate{GuildID: guild, Presence: p}
}

func (f *fixture) live()    { f.Send(presence(user, "https://www.twitch.tv/ada")) }
func (f *fixture) offline() { f.Send(presence(user, "")) }

func (f *fixture) wantPosts(want int) {
	f.t.Helper()
	if got := len(f.Discord.CallsTo("ChannelMessageSendComplex")); got != want {
		f.t.Fatalf("%d posts, want %d", got, want)
	}
}

func (f *fixture) post() *discordgo.MessageSend {
	f.t.Helper()
	sends := f.Discord.CallsTo("ChannelMessageSendComplex")
	if len(sends) != 1 || sends[0].Args[0] != "promo" {
		f.t.Fatalf("sends %+v", sends)
	}
	return sends[0].Args[1].(*discordgo.MessageSend)
}

func TestGoingLiveIsPosted(t *testing.T) {
	f := ready(t)
	f.live()
	got := f.post()
	want := "🎥 ada is now live on Twitch!\nWinterfest\n🔗 Watch here: https://www.twitch.tv/ada"
	if got.Content != want {
		t.Fatalf("content %q", got.Content)
	}
	if a := got.AllowedMentions; a == nil || a.Parse == nil || len(a.Parse)+len(a.Users)+len(a.Roles) != 0 {
		t.Fatalf("a post must ping nobody: %+v", a)
	}
}

func TestMemberMissingFromTheCacheIsFetched(t *testing.T) {
	f := setup(t, enabled)
	f.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild}})
	f.Discord.AddMember(&discordgo.Member{GuildID: guild, Nick: "Ada L", User: &discordgo.User{ID: user, Username: "ada"}})
	f.live()
	if got := f.post().Content; !strings.Contains(got, "Ada L is now live") {
		t.Fatalf("content %q", got)
	}
}

func TestOnlyMembersAtTheLevelArePosted(t *testing.T) {
	f := ready(t)
	f.xp.total = level5 - 1
	f.live()
	f.wantPosts(0)

	// Reaching the level mid-stream waits for the next stream.
	f.xp.total = level5
	f.live()
	f.wantPosts(0)

	f.offline()
	f.Advance(time.Hour)
	f.live()
	f.wantPosts(1)
}

func TestBotsAreNeverPosted(t *testing.T) {
	f := ready(t)
	f.Send(presence("robot", "https://www.twitch.tv/ada"))
	f.wantPosts(0)
}

func TestOnlyTwitchChannelLinksCount(t *testing.T) {
	for url, want := range map[string]int{
		"https://twitch.tv/Ada_1":             1,
		"https://m.twitch.tv/ada/":            1,
		"http://www.twitch.tv/ada":            0,
		"https://www.twitch.tv/":              0,
		"https://www.twitch.tv/ada/clip/x":    0,
		"https://www.twitch.tv.evil.test/ada": 0,
		"https://evil.test/www.twitch.tv":     0,
		"https://www.twitch.tv@evil.test/ada": 0,
		"https://ada@www.twitch.tv/ada":       0,
		"https://www.twitch.tv/%40everyone":   0,
		"https://www.twitch.tv/a%2Fb":         0,
		"https://www.twitch.tv:8443/ada":      0,
		"https://www.youtube.com/ada":         0,
		"":                                    0,
	} {
		t.Run(url, func(t *testing.T) {
			f := ready(t)
			f.Send(presence(user, url))
			f.wantPosts(want)
		})
	}
}

func TestMemberTextIsShownAsTyped(t *testing.T) {
	f := ready(t)
	p := presence(user, "https://www.twitch.tv/ada?x=@everyone")
	p.Activities[0].Details = "**big**\n@everyone [free](https://evil.test) \u202ediscord.gg/abc " + strings.Repeat("x", 5000)
	f.Send(p)
	got := f.post().Content
	if !strings.Contains(got, `\*\*big\*\* @everyone \[free\]\(https\:\/\/evil\.test\) discord\.gg\/abc`) || strings.Count(got, "\n") != 2 {
		t.Fatalf("content %q", got)
	}
	if !strings.HasSuffix(got, "https://www.twitch.tv/ada") || len([]rune(got)) > 2000 {
		t.Fatalf("content of %d characters ends %q", len([]rune(got)), got[len(got)-40:])
	}
}

func TestAStreamIsPostedOnceHoweverLongItRuns(t *testing.T) {
	f := ready(t)
	f.live()
	f.Advance(7 * time.Hour)
	p := presence(user, "https://www.twitch.tv/ada")
	p.Activities[0].Details, p.Activities[0].CreatedAt = "New title", f.Now()
	f.Send(p)
	f.wantPosts(1)

	f.offline()
	f.Advance(29 * time.Minute)
	f.live()
	f.wantPosts(1)

	f.offline()
	f.Advance(30 * time.Minute)
	f.live()
	f.wantPosts(2)
}

func TestCooldownBetweenStreams(t *testing.T) {
	f := ready(t)
	f.live()
	f.offline()
	f.Advance(6*time.Hour - time.Second)
	f.live()
	f.wantPosts(1)

	f.offline()
	f.Advance(time.Hour)
	f.live()
	f.wantPosts(2)
}

func TestStreamsAlreadyRunningAreNotPosted(t *testing.T) {
	t.Run("at start", func(t *testing.T) {
		f := setup(t, enabled)
		f.Send(guildCreate(true))
		f.live()
		f.wantPosts(0)
	})
	t.Run("presence handled before the guild", func(t *testing.T) {
		f := setup(t, enabled)
		f.Discord.AddMember(&discordgo.Member{GuildID: guild, User: &discordgo.User{ID: user, Username: "ada"}})
		f.Send(&discordgo.Ready{Guilds: []*discordgo.Guild{{ID: guild, Unavailable: true}}})
		f.live()
		f.Send(guildCreate(true))
		f.live()
		f.wantPosts(0)
	})
	t.Run("started during an outage", func(t *testing.T) {
		f := ready(t)
		f.Send(&discordgo.Ready{})
		f.live()
		f.Send(guildCreate(true))
		f.live()
		f.wantPosts(0)
	})
	t.Run("ended during an outage", func(t *testing.T) {
		f := setup(t, enabled)
		f.Send(guildCreate(true))
		f.Send(guildCreate(false))
		f.Advance(time.Hour)
		f.live()
		f.wantPosts(1)
	})
}

// Handlers run on goroutines of their own, in any order.
func TestAnOvertakenOfflineDoesNotEndTheStream(t *testing.T) {
	f := ready(t)
	f.live()
	f.Router.Dispatch(t.Context(), presence(user, ""))
	f.Advance(7 * time.Hour)
	f.live()
	f.wantPosts(1)
}

func TestConcurrentPresencesPostOnce(t *testing.T) {
	f := ready(t)
	var wg sync.WaitGroup
	for range 32 {
		// discordgo updates its cache one event at a time and only then hands
		// each event to a goroutine.
		p := presence(user, "https://www.twitch.tv/ada")
		if err := f.Deps.State.OnInterface(&discordgo.Session{StateEnabled: true}, p); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() { f.Router.Dispatch(t.Context(), p) })
	}
	wg.Wait()
	f.wantPosts(1)
}

func TestFailedPostFreesTheCooldown(t *testing.T) {
	f := ready(t)
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": errors.New("missing permissions")}
	f.live()
	f.live()
	f.wantPosts(1)

	f.Discord.Errs = nil
	f.offline()
	f.Advance(time.Hour)
	f.live()
	f.wantPosts(2)
}

func TestPostCutOffByShutdownFreesTheCooldown(t *testing.T) {
	f := ready(t)
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": context.Canceled}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := presence(user, "https://www.twitch.tv/ada")
	if err := f.Deps.State.PresenceAdd(guild, &p.Presence); err != nil {
		t.Fatal(err)
	}
	f.Router.Dispatch(ctx, p)
	f.wantPosts(1)
	if !f.store.last.IsZero() {
		t.Fatal("the claim outlived the failed post")
	}
}

func TestReadFailuresPostNothing(t *testing.T) {
	f := ready(t)
	f.xp.err = errors.New("database down")
	f.live()
	f.wantPosts(0)

	f = ready(t)
	f.store.err = errors.New("database down")
	f.live()
	f.wantPosts(0)
}

func TestOffUnlessFullyConfigured(t *testing.T) {
	for _, section := range []string{
		`{}`,
		`{"channel_id":"promo","min_level":5}`,
		`{"enabled":true,"channel_id":"promo"}`,
		`{"enabled":true,"min_level":5}`,
		`{"enabled":true,"channel_id":"promo","min_level":5,"typo":1}`,
	} {
		t.Run(section, func(t *testing.T) {
			f := setup(t, section)
			f.Send(guildCreate(false))
			f.live()
			f.wantPosts(0)
			if err := f.Router.RegisterCommands(f.Discord, "app"); err != nil {
				t.Fatal(err)
			}
			if cmds := f.Discord.CallsTo("ApplicationCommandBulkOverwrite")[0].Args[2].([]*discordgo.ApplicationCommand); len(cmds) != 0 {
				t.Fatalf("commands %+v", cmds)
			}
		})
	}
}

func (f *fixture) command(guildID, sub string) string {
	f.t.Helper()
	f.Send(&discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		Type: discordgo.InteractionApplicationCommand, GuildID: guildID,
		Member: &discordgo.Member{User: &discordgo.User{ID: user}},
		Data: discordgo.ApplicationCommandInteractionData{Name: "promo",
			Options: []*discordgo.ApplicationCommandInteractionDataOption{{Name: sub, Type: discordgo.ApplicationCommandOptionSubCommand}}},
	}})
	calls := f.Discord.CallsTo("InteractionRespond")
	data := calls[len(calls)-1].Args[1].(*discordgo.InteractionResponse).Data
	if data.Flags != discordgo.MessageFlagsEphemeral {
		f.t.Fatal("only the caller may see the answer")
	}
	return data.Content
}

func TestOptOut(t *testing.T) {
	f := ready(t)
	f.xp.total = 0
	if got := f.command(guild, "off"); !strings.Contains(got, "will not be shared") {
		t.Fatalf("answer %q", got)
	}
	f.xp.total = level5
	f.live()
	f.wantPosts(0)

	f.command(guild, "on")
	f.offline()
	f.Advance(time.Hour)
	f.live()
	f.wantPosts(1)
}

func TestOptOutThatIsNotSavedSaysSo(t *testing.T) {
	f := ready(t)
	f.store.err = errors.New("database down")
	if got := f.command(guild, "off"); !strings.Contains(got, "could not be saved") {
		t.Fatalf("answer %q", got)
	}
}

func TestCommandWhereThePromoIsOff(t *testing.T) {
	f := ready(t)
	if got := f.command("2", "off"); got != "Stream sharing is off in this server." {
		t.Fatalf("answer %q", got)
	}
}

// TestMemberNotInCacheTestsFetchFromDiscord tests that when a member is not
// in the state cache, the module fetches it from Discord.
func TestMemberNotInCacheTestsFetchFromDiscord(t *testing.T) {
	f := setup(t, enabled)
	f.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild}})
	// Member not in cache; the presence event will trigger a cache fetch.
	f.Discord.AddMember(&discordgo.Member{GuildID: guild, User: &discordgo.User{ID: user, Username: "ada"}})
	f.live()
	if got := f.post().Content; !strings.Contains(got, "ada is now live") {
		t.Fatalf("content %q", got)
	}
}

// TestPostWithXPError tests that a failure reading XP prevents posting.
func TestPostWithXPError(t *testing.T) {
	f := ready(t)
	f.xp.err = errors.New("database down")
	f.live()
	f.wantPosts(0)

	f = ready(t)
	f.store.err = errors.New("database down")
	f.live()
	f.wantPosts(0)
}

// TestStreamingWithClipURL tests that Twitch clip URLs do not count as streaming.
func TestStreamingWithClipURL(t *testing.T) {
	for url, want := range map[string]int{
		"https://twitch.tv/Ada_1/clip/x":   0,
		"https://www.twitch.tv/ada/clip/x": 0,
	} {
		t.Run(url, func(t *testing.T) {
			f := ready(t)
			f.Send(presence(user, url))
			f.wantPosts(want)
		})
	}
}

// TestCooldownAfterSuccessfulPost tests that a successful post advances the cooldown
// and a subsequent stream within cooldown is not posted.
func TestCooldownAfterSuccessfulPost(t *testing.T) {
	f := ready(t)
	f.live()
	f.wantPosts(1)

	f.offline()
	f.Advance(6*time.Hour - time.Second)
	f.live()
	f.wantPosts(1) // still in cooldown

	f.offline()
	f.Advance(time.Hour)
	f.live()
	f.wantPosts(2) // cooldown expired
}

// TestCommandOffWhenNotConfigured tests that /promo off reports off when promo
// is not configured for the guild.
func TestCommandOffWhenNotConfigured(t *testing.T) {
	f := ready(t)
	if got := f.command("2", "off"); got != "Stream sharing is off in this server." {
		t.Fatalf("answer %q", got)
	}
}
