package levels_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
	"libs/go/blazebot/levels"
)

const (
	guild = "1"
	user  = "u"
	// Total XP at which each level starts.
	level1  = 100
	level5  = 1150
	level10 = 4675
	level20 = 23850
)

func sortMembers(m []levels.Member) {
	slices.SortFunc(m, func(a, b levels.Member) int {
		return cmp.Or(cmp.Compare(b.XP, a.XP), cmp.Compare(a.UserID, b.UserID))
	})
}

const tiers = `"tiers":[{"level":20,"role_id":"flame"},{"level":5,"role_id":"spark"},{"level":10,"role_id":"ember"}]`

func guildsJSON(section string) string {
	return `{"guilds":{"1":{"levels":{` + section + `}}}}`
}

type options struct {
	section string
	cfg     config.App
	intN    func(int) int
}

// gateway wires the module to a fake store; the award is the minimum 15 XP
// unless intN says otherwise.
func gateway(t *testing.T, o options) (*bottest.Gateway, *fakeStore) {
	t.Helper()
	gw, store, _ := gatewayAndModule(t, o)
	return gw, store
}

func gatewayAndModule(t *testing.T, o options) (*bottest.Gateway, *fakeStore, bot.Module) {
	t.Helper()
	store := newStore()
	if o.intN == nil {
		o.intN = func(int) int { return 0 }
	}
	module := levels.NewWith(levels.Options{Store: store, IntN: o.intN})
	gw := bottest.NewGatewayWith(t, bottest.Options{Cfg: o.cfg, GuildsJSON: guildsJSON(o.section)}, module)
	return gw, store, module
}

// settle waits for the backfills started so far, as shutdown does.
func settle(t *testing.T, module bot.Module) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := module.(bot.Runner).Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func message(channel string, roles ...string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "m",
		GuildID:   guild,
		ChannelID: channel,
		Author:    &discordgo.User{ID: user},
		Member:    &discordgo.Member{Roles: roles},
	}}
}

// roleCalls renders role changes as "+role user" and "-role user".
func roleCalls(f *bottest.FakeDiscord) []string {
	var out []string
	for _, c := range f.Calls {
		sign := map[string]string{"GuildMemberRoleAdd": "+", "GuildMemberRoleRemove": "-"}[c.Method]
		if sign != "" {
			out = append(out, fmt.Sprintf("%s%s %s", sign, c.Args[2], c.Args[1]))
		}
	}
	return out
}

func wantRoles(t *testing.T, f *bottest.FakeDiscord, want ...string) {
	t.Helper()
	if got := roleCalls(f); !slices.Equal(got, want) {
		t.Fatalf("role changes %q, want %q", got, want)
	}
}

func TestOneAwardPerMemberPerMinute(t *testing.T) {
	gw, store := gateway(t, options{})

	gw.Send(message("c"))
	gw.Advance(59 * time.Second)
	gw.Send(message("other"))
	if got := store.get(guild, user); got.xp != 15 || got.messages != 1 {
		t.Fatalf("inside the cooldown: %+v", got)
	}
	gw.Advance(time.Second)
	gw.Send(message("c"))
	if got := store.get(guild, user); got.xp != 30 || got.messages != 2 {
		t.Fatalf("after the cooldown: %+v", got)
	}
}

func TestAwardIsRandomBetween15And25(t *testing.T) {
	for want, intN := range map[int64]func(int) int{
		15: func(int) int { return 0 },
		25: func(n int) int { return n - 1 },
	} {
		gw, store := gateway(t, options{intN: intN})
		gw.Send(message("c"))
		if got := store.get(guild, user).xp; got != want {
			t.Errorf("award %d, want %d", got, want)
		}
	}
}

func TestDefaultRandomStaysInBounds(t *testing.T) {
	store := newStore()
	gw := bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: guildsJSON("")},
		levels.NewWith(levels.Options{Store: store}))
	var last int64
	for range 200 {
		gw.Send(message("c"))
		total := store.get(guild, user).xp
		if got := total - last; got < 15 || got > 25 {
			t.Fatalf("award %d", got)
		}
		last = total
		gw.Advance(time.Minute)
	}
}

func TestMessagesThatDoNotCount(t *testing.T) {
	cases := map[string]func(*discordgo.MessageCreate){
		"bot":              func(m *discordgo.MessageCreate) { m.Author.Bot = true },
		"webhook":          func(m *discordgo.MessageCreate) { m.WebhookID = "hook" },
		"direct message":   func(m *discordgo.MessageCreate) { m.GuildID = "" },
		"no author":        func(m *discordgo.MessageCreate) { m.Author = nil },
		"system message":   func(m *discordgo.MessageCreate) { m.Type = discordgo.MessageTypeGuildMemberJoin },
		"excluded channel": func(m *discordgo.MessageCreate) { m.ChannelID = "quiet" },
		"excluded thread":  func(m *discordgo.MessageCreate) { m.ChannelID = "thread" },
		"unconfigured":     func(m *discordgo.MessageCreate) { m.GuildID = "2" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			gw, store := gateway(t, options{section: `"excluded_channel_ids":["quiet"]`})
			gw.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild, Threads: []*discordgo.Channel{
				{ID: "thread", GuildID: guild, ParentID: "quiet", Type: discordgo.ChannelTypeGuildPublicThread},
			}}})
			m := message("c")
			change(m)
			gw.Send(m)
			if len(store.rows) != 0 {
				t.Fatalf("counted: %+v", store.rows)
			}
		})
	}
}

func TestRepliesCount(t *testing.T) {
	gw, store := gateway(t, options{})
	m := message("c")
	m.Type = discordgo.MessageTypeReply
	gw.Send(m)
	if store.get(guild, user).xp != 15 {
		t.Fatal("a reply is an ordinary message")
	}
}

func TestLevelUpPostsOnlyInTheLevelUpChannel(t *testing.T) {
	gw, store := gateway(t, options{section: `"levelup_channel_id":"ups"`})
	store.set(guild, user, level1-15)
	gw.Send(message("chat"))

	sends := gw.Discord.CallsTo("ChannelMessageSendComplex")
	if len(sends) != 1 || sends[0].Args[0] != "ups" {
		t.Fatalf("sends %+v", sends)
	}
	got := sends[0].Args[1].(*discordgo.MessageSend)
	if got.Content != "GG <@u>, you just advanced to level 1!" {
		t.Fatalf("content %q", got.Content)
	}
	allowed := got.AllowedMentions
	if allowed == nil || len(allowed.Parse) != 0 || !slices.Equal(allowed.Users, []string{user}) {
		t.Fatalf("only the member may be pinged: %+v", allowed)
	}

	gw.Discord.Reset()
	gw.Advance(time.Minute)
	gw.Send(message("chat"))
	if len(gw.Discord.Calls) != 0 {
		t.Fatalf("no level gained, yet %+v", gw.Discord.Calls)
	}
}

func TestLevelUpMessageTemplate(t *testing.T) {
	gw, store := gateway(t, options{section: `"levelup_channel_id":"ups","levelup_message":"{user} is {level}"`})
	store.set(guild, user, level5-15)
	gw.Send(message("chat"))
	got := gw.Discord.CallsTo("ChannelMessageSendComplex")[0].Args[1].(*discordgo.MessageSend).Content
	if got != "<@u> is 5" {
		t.Fatalf("content %q", got)
	}
}

func TestLevelUpWithoutAChannelStaysQuiet(t *testing.T) {
	gw, store := gateway(t, options{section: tiers})
	store.set(guild, user, level5-15)
	gw.Send(message("chat"))
	if sends := gw.Discord.CallsTo("ChannelMessageSendComplex"); len(sends) != 0 {
		t.Fatalf("sends %+v", sends)
	}
	wantRoles(t, gw.Discord, "+spark u")
}

func TestHighestTierReplacesLowerOnes(t *testing.T) {
	gw, store := gateway(t, options{section: tiers})
	store.set(guild, user, level10-15)
	gw.Send(message("c", "spark", "moderator"))
	wantRoles(t, gw.Discord, "+ember u", "-spark u")
}

// A threshold raised after they earned the role leaves a member holding a tier
// above their level.
func TestTierAboveLevelIsKeptAsTheOnlyTier(t *testing.T) {
	gw, store := gateway(t, options{section: tiers})
	store.set(guild, user, level10-15)
	gw.Send(message("c", "flame"))
	wantRoles(t, gw.Discord)

	gw.Discord.Reset()
	store.set(guild, user, level10-15)
	gw.Send(message("c", "spark", "flame"))
	wantRoles(t, gw.Discord, "-spark u")
}

func TestRoleSharedWithAHigherTierIsNotTaken(t *testing.T) {
	gw, store := gateway(t, options{section: `"tiers":[{"level":5,"role_id":"a"},{"level":10,"role_id":"a"}]`})
	store.set(guild, user, level5-15)
	gw.Send(message("c", "a"))
	wantRoles(t, gw.Discord)
}

func TestRoleOfAReachedTierDoesNotCountAsHigher(t *testing.T) {
	gw, store := gateway(t, options{section: `"tiers":[{"level":5,"role_id":"a"},{"level":10,"role_id":"b"},{"level":20,"role_id":"a"}]`})
	store.set(guild, user, level10-15)
	gw.Send(message("c", "a"))
	wantRoles(t, gw.Discord, "+b u", "-a u")
}

func TestStackedTiersKeepATierAboveLevel(t *testing.T) {
	gw, store := gateway(t, options{section: tiers + `,"stack_tiers":true`})
	store.set(guild, user, level10-15)
	gw.Send(message("c", "flame"))
	wantRoles(t, gw.Discord, "+spark u", "+ember u")
}

func TestStackedTiersKeepEveryEarnedRole(t *testing.T) {
	gw, store := gateway(t, options{section: tiers + `,"stack_tiers":true`})
	store.set(guild, user, level20-15)
	gw.Send(message("c", "ember"))
	wantRoles(t, gw.Discord, "+spark u", "+flame u")
}

func TestLevelUpBelowTheFirstTierChangesNoRoles(t *testing.T) {
	gw, store := gateway(t, options{section: tiers})
	store.set(guild, user, level1-15)
	gw.Send(message("c", "spark"))
	wantRoles(t, gw.Discord)
}

func TestFailedGrantKeepsTheOldTier(t *testing.T) {
	gw, store := gateway(t, options{section: tiers})
	gw.Discord.Errs = map[string]error{"GuildMemberRoleAdd": errors.New("missing permissions")}
	store.set(guild, user, level10-15)
	gw.Send(message("c", "spark"))
	wantRoles(t, gw.Discord, "+ember u")
}

func TestStoreFailureAnnouncesNothing(t *testing.T) {
	gw, store := gateway(t, options{section: `"levelup_channel_id":"ups",` + tiers})
	store.err = errors.New("database down")
	gw.Send(message("c"))
	if len(gw.Discord.Calls) != 0 {
		t.Fatalf("calls %+v", gw.Discord.Calls)
	}
}

func TestShadowModeOnlyLogs(t *testing.T) {
	var out bytes.Buffer
	fake := &bottest.FakeDiscord{}
	log := slog.New(slog.NewTextHandler(&out, nil))
	store := newStore()
	store.set(guild, user, level10-15)
	guilds, err := config.ParseGuilds([]byte(guildsJSON(`"shadow":true,"levelup_channel_id":"ups",` + tiers)))
	if err != nil {
		t.Fatal(err)
	}
	router := bot.NewRouter(config.App{}, log)
	deps := bot.Deps{Discord: fake, State: discordgo.NewState(), Guilds: guilds, Log: log, Now: time.Now}
	if err := bot.InitModules(router, deps, levels.NewWith(levels.Options{Store: store})); err != nil {
		t.Fatal(err)
	}

	m := message("c", "spark")
	m.Content = "private words"
	router.Dispatch(t.Context(), m)

	if len(fake.Calls) != 0 {
		t.Fatalf("shadow mode touched Discord: %+v", fake.Calls)
	}
	if store.get(guild, user).xp <= level10-15 {
		t.Fatal("shadow mode still counts XP")
	}
	for _, want := range []string{"shadow", "level=10", "add=[ember]", "remove=[spark]"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "private words") {
		t.Fatalf("message content logged: %s", out.String())
	}
}

func member(id string, roles ...string) *discordgo.Member {
	return &discordgo.Member{
		GuildID: guild, User: &discordgo.User{ID: id}, Roles: roles,
		JoinedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func available(members ...*discordgo.Member) *discordgo.GuildCreate {
	return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild, Members: members}}
}

func TestGuildAvailabilityBackfillsTierRoles(t *testing.T) {
	gw, store, module := gatewayAndModule(t, options{section: tiers + `,"levelup_channel_id":"ups"`})
	store.set(guild, "cached", level10)
	store.set(guild, "uncached", level5)
	store.set(guild, "left", level5+1)
	store.set(guild, "current", level5+2)
	store.set(guild, "newbie", level1)
	gw.Discord.AddMember(member("uncached"))

	gw.Send(available(member("cached", "spark"), member("current", "spark")))
	settle(t, module)

	wantRoles(t, gw.Discord, "+ember cached", "-spark cached", "+spark uncached")
	var looked []any
	for _, c := range gw.Discord.CallsTo("GuildMember") {
		looked = append(looked, c.Args[1])
	}
	// Only members missing from the cache who could be owed a role are fetched.
	if !slices.Equal(looked, []any{"left", "uncached"}) {
		t.Fatalf("fetched %v", looked)
	}
	if sends := gw.Discord.CallsTo("ChannelMessageSendComplex"); len(sends) != 0 {
		t.Fatalf("backfill must not announce: %+v", sends)
	}
}

// A presence update caches a member with no join date and no roles, which says
// nothing about the roles they hold.
func TestBackfillFetchesPresenceOnlyMembers(t *testing.T) {
	gw, store, module := gatewayAndModule(t, options{section: tiers})
	store.set(guild, user, level10)
	gw.Discord.AddMember(member(user, "spark"))

	gw.Send(available(&discordgo.Member{GuildID: guild, User: &discordgo.User{ID: user}}))
	settle(t, module)

	wantRoles(t, gw.Discord, "+ember u", "-spark u")
}

func TestBackfillSkips(t *testing.T) {
	cases := map[string]struct {
		o     options
		event *discordgo.GuildCreate
	}{
		"shadow":      {options{section: tiers + `,"shadow":true`}, available()},
		"no tiers":    {options{}, available()},
		"not allowed": {options{section: tiers, cfg: config.App{WhitelistedGuilds: []string{"2"}}}, available()},
		"unavailable": {options{section: tiers}, &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: guild, Unavailable: true}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			gw, store, module := gatewayAndModule(t, c.o)
			store.set(guild, user, level10)
			gw.Discord.AddMember(member(user))
			gw.Send(c.event)
			settle(t, module)
			wantRoles(t, gw.Discord)
		})
	}
}

type gatedStore struct {
	*fakeStore
	gate chan struct{}
}

func (s gatedStore) Members(ctx context.Context, guild string) ([]levels.Member, error) {
	<-s.gate
	return s.fakeStore.Members(ctx, guild)
}

// Handlers of one event run in turn, and the core asks for the member list
// after the modules have seen the guild.
func TestBackfillDoesNotHoldUpTheGuildEvent(t *testing.T) {
	store := gatedStore{newStore(), make(chan struct{})}
	gw := bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: guildsJSON(tiers)},
		levels.NewWith(levels.Options{Store: store}))

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		gw.Send(available())
	}()
	defer close(store.gate)
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("the guild event waited for the backfill")
	}
}

// levellingStore lets the member level up just after the backfill has listed
// everyone.
type levellingStore struct{ *fakeStore }

func (s levellingStore) Members(ctx context.Context, guild string) ([]levels.Member, error) {
	members, err := s.fakeStore.Members(ctx, guild)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set(guild, user, level10)
	return members, err
}

func TestBackfillDoesNotUndoAConcurrentLevelUp(t *testing.T) {
	store := levellingStore{newStore()}
	store.set(guild, user, level5)
	module := levels.NewWith(levels.Options{Store: store})
	gw := bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: guildsJSON(tiers)}, module)

	// The level-up has already swapped the lower tier role for the higher one.
	gw.Send(available(member(user, "ember")))
	settle(t, module)

	wantRoles(t, gw.Discord)
}
