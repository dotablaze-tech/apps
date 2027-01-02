package welcome_test

import (
	"context"
	"errors"
	"image/jpeg"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
	"libs/go/blazebot/welcome"
)

const guilds = `{"guilds":{
	"1":{"welcome":{"channel_id":"10","auto_role_ids":["20","21"],"server_name":"Fallback"}},
	"9":{"welcome":{"channel_id":"90","auto_role_ids":["91"]}}
}}`

type fixture struct {
	*bottest.Gateway
	t     *testing.T
	store *memStore
}

func setup(t *testing.T, o bottest.Options) fixture {
	t.Helper()
	if o.GuildsJSON == "" {
		o.GuildsJSON = guilds
	}
	if o.Cfg.Mode == "" {
		o.Cfg.Mode = config.ModeProduction
	}
	s := newMemStore()
	f := fixture{Gateway: bottest.NewGatewayWith(t, o, welcome.New(welcome.WithStore(s))), t: t, store: s}
	// Seeded directly so that no GuildCreate catch-up runs.
	if err := f.Deps.State.GuildAdd(&discordgo.Guild{ID: "1", Name: "Blazes"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) member(id string, roles ...string) *discordgo.Member {
	return &discordgo.Member{
		GuildID:  "1",
		User:     &discordgo.User{ID: id},
		JoinedAt: f.Now(),
		Roles:    roles,
	}
}

func (f fixture) join(m *discordgo.Member) {
	f.t.Helper()
	f.Send(&discordgo.GuildMemberAdd{Member: m})
}

func (f fixture) update(m *discordgo.Member) {
	f.t.Helper()
	f.Send(&discordgo.GuildMemberUpdate{Member: m})
}

func (f fixture) posts() []*discordgo.MessageSend {
	var out []*discordgo.MessageSend
	for _, c := range f.Discord.CallsTo("ChannelMessageSendComplex") {
		out = append(out, c.Args[1].(*discordgo.MessageSend))
	}
	return out
}

// grants lists role additions as "user:role".
func (f fixture) grants() []string {
	var out []string
	for _, c := range f.Discord.CallsTo("GuildMemberRoleAdd") {
		out = append(out, c.Args[1].(string)+":"+c.Args[2].(string))
	}
	return out
}

func wantGrants(t *testing.T, f fixture, want ...string) {
	t.Helper()
	if got := f.grants(); !slices.Equal(got, want) {
		t.Fatalf("grants %v, want %v", got, want)
	}
}

func TestJoinPostsWelcomeMentioningOnlyTheMember(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.join(f.member("5"))

	calls := f.Discord.CallsTo("ChannelMessageSendComplex")
	if len(calls) != 1 || calls[0].Args[0] != "10" {
		t.Fatalf("calls %+v", f.Discord.Calls)
	}
	msg := calls[0].Args[1].(*discordgo.MessageSend)
	if msg.Content != "Hey <@5>, welcome to Blazes!" {
		t.Fatalf("content %q", msg.Content)
	}
	// An empty, non-nil Parse is what stops @everyone and role pings.
	want := &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}, Users: []string{"5"}}
	if !reflect.DeepEqual(msg.AllowedMentions, want) {
		t.Fatalf("allowed mentions %+v", msg.AllowedMentions)
	}
	r, _, _ := f.store.Get(context.Background(), "1", "5")
	if !r.WelcomedAt.Equal(f.Now()) {
		t.Fatalf("welcomed_at %v", r.WelcomedAt)
	}
}

func TestTemplateAndServerNameFallback(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"welcome":{
		"channel_id":"10","template":"{user} joined **{server}**","server_name":"Fallback"}}}}`})
	f.join(f.member("5"))
	if err := f.Deps.State.GuildRemove(&discordgo.Guild{ID: "1"}); err != nil {
		t.Fatal(err)
	}
	f.join(f.member("6"))

	posts := f.posts()
	if len(posts) != 2 || posts[0].Content != "<@5> joined **Blazes**" || posts[1].Content != "<@6> joined **Fallback**" {
		t.Fatalf("posts %+v", posts)
	}
}

func TestBotsAreSkipped(t *testing.T) {
	f := setup(t, bottest.Options{})
	m := f.member("5")
	m.User.Bot = true
	f.join(m)
	f.update(m)
	if len(f.Discord.Calls) != 0 {
		t.Fatalf("calls %+v", f.Discord.Calls)
	}
}

func TestNonAllowedGuildAndUnconfiguredGuildAreIgnored(t *testing.T) {
	f := setup(t, bottest.Options{Cfg: config.App{WhitelistedGuilds: []string{"1", "2"}}})
	for _, g := range []string{"9", "2"} {
		m := f.member("5")
		m.GuildID = g
		f.join(m)
		f.update(m)
		f.Send(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: g, Members: []*discordgo.Member{m}}})
	}
	if len(f.Discord.Calls) != 0 {
		t.Fatalf("calls %+v", f.Discord.Calls)
	}
}

func TestJoinGrantsMissingAutoRolesOnly(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.join(f.member("5", "20", "99"))

	wantGrants(t, f, "5:21")
	if n := len(f.Discord.CallsTo("GuildMemberRoleRemove")); n != 0 {
		t.Fatalf("removed %d roles", n)
	}
	r, _, _ := f.store.Get(context.Background(), "1", "5")
	if !r.RolesGrantedAt.Equal(f.Now()) {
		t.Fatalf("roles_granted_at %v", r.RolesGrantedAt)
	}
}

func TestPendingMemberGetsRolesAfterScreening(t *testing.T) {
	f := setup(t, bottest.Options{})
	m := f.member("5")
	m.Pending = true
	f.join(m)
	if len(f.posts()) != 1 {
		t.Fatal("a pending member is welcomed at once")
	}
	still := f.member("5")
	still.Pending = true
	f.update(still)
	wantGrants(t, f)

	f.Advance(time.Minute)
	done := f.member("5")
	done.JoinedAt = m.JoinedAt
	f.update(done)
	wantGrants(t, f, "5:20", "5:21")

	// The updates our own grants cause, and later removals by a moderator,
	// must not grant again.
	f.update(f.member("5", "20", "21"))
	f.update(f.member("5"))
	wantGrants(t, f, "5:20", "5:21")
	if len(f.posts()) != 1 {
		t.Fatal("updates must not post")
	}
}

// Without a welcome channel nothing is recorded at join, so the transition out
// of pending is the only evidence that roles are owed.
func TestPendingFlowWithoutWelcomeChannel(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"welcome":{"auto_role_ids":["20"]}}}}`})
	m := f.member("5")
	m.Pending = true
	f.join(m)
	f.update(f.member("5"))
	wantGrants(t, f, "5:20")
	if len(f.posts()) != 0 {
		t.Fatal("no channel, no post")
	}
}

func TestUpdateOfAMemberTheBotNeverSawJoinIsIgnored(t *testing.T) {
	f := setup(t, bottest.Options{})
	if err := f.Deps.State.MemberAdd(f.member("5")); err != nil {
		t.Fatal(err)
	}
	f.update(f.member("5", "99"))
	wantGrants(t, f)
}

func TestDuplicateAddDoesNotRepeat(t *testing.T) {
	f := setup(t, bottest.Options{})
	m := f.member("5")
	f.join(m)
	f.Advance(time.Second)
	again := *m
	again.Roles = nil
	f.join(&again)

	if len(f.posts()) != 1 {
		t.Fatalf("posts %d", len(f.posts()))
	}
	wantGrants(t, f, "5:20", "5:21")
}

// Discord's clock can be ahead of ours.
func TestDuplicateAddWithClockSkewDoesNotRepeat(t *testing.T) {
	f := setup(t, bottest.Options{})
	m := f.member("5")
	m.JoinedAt = f.Now().Add(time.Minute)
	f.join(m)
	f.join(m)
	if len(f.posts()) != 1 {
		t.Fatalf("posts %d", len(f.posts()))
	}
	wantGrants(t, f, "5:20", "5:21")
}

func TestRejoinIsWelcomedAndGrantedAgain(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.join(f.member("5"))
	f.Advance(time.Hour)
	f.Send(&discordgo.GuildMemberRemove{Member: f.member("5")})
	f.Advance(time.Hour)
	f.join(f.member("5"))

	if len(f.posts()) != 2 {
		t.Fatalf("posts %d", len(f.posts()))
	}
	wantGrants(t, f, "5:20", "5:21", "5:20", "5:21")
}

func TestFailedPostIsNotRecordedAsWelcomed(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusForbidden},
	}}
	m := f.member("5")
	f.join(m)
	if r, _, _ := f.store.Get(context.Background(), "1", "5"); !r.WelcomedAt.IsZero() {
		t.Fatalf("welcomed_at %v", r.WelcomedAt)
	}
	wantGrants(t, f, "5:20", "5:21")

	refused := len(f.posts()) // The banner send and its text-only fallback.
	f.Discord.Errs = nil
	f.join(m)
	if len(f.posts()) != refused+1 {
		t.Fatalf("a redelivered join must retry, posts %d after %d refused", len(f.posts()), refused)
	}
}

func TestFailedGrantIsRetriedOnNextUpdate(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"GuildMemberRoleAdd": errors.New("missing permissions")}
	f.join(f.member("5"))
	if r, _, _ := f.store.Get(context.Background(), "1", "5"); !r.RolesGrantedAt.IsZero() {
		t.Fatalf("roles_granted_at %v", r.RolesGrantedAt)
	}
	f.Discord.Errs = nil
	f.Discord.Reset()
	f.update(f.member("5"))
	wantGrants(t, f, "5:20", "5:21")
}

func guildCreate(members ...*discordgo.Member) *discordgo.GuildCreate {
	return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: "1", Name: "Blazes", Members: members}}
}

func TestCatchUpGrantsOnlyWhereOwed(t *testing.T) {
	f := setup(t, bottest.Options{})
	missed := f.member("5", "20")
	pending := f.member("6")
	pending.Pending = true
	automaton := f.member("7")
	automaton.User.Bot = true
	granted := f.member("8")
	if err := f.store.MarkRolesGranted(context.Background(), "1", "8", f.Now()); err != nil {
		t.Fatal(err)
	}
	holder := f.member("9", "20", "21")

	f.Send(guildCreate(missed, pending, automaton, granted, holder))
	wantGrants(t, f, "5:21")
	if len(f.posts()) != 0 {
		t.Fatal("catch-up must not post")
	}

	// A holder is recorded, so a later removal by a moderator survives the
	// next restart.
	f.Send(guildCreate(f.member("9")))
	wantGrants(t, f, "5:21")
}

func TestCatchUpGrantsAgainAfterARejoinTheBotMissed(t *testing.T) {
	f := setup(t, bottest.Options{})
	if err := f.store.MarkRolesGranted(context.Background(), "1", "5", f.Now()); err != nil {
		t.Fatal(err)
	}
	f.Advance(time.Hour)
	f.Send(guildCreate(f.member("5")))
	wantGrants(t, f, "5:20", "5:21")
}

func TestCatchUpIsBounded(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"welcome":{"auto_role_ids":["20"]}}}}`})
	var members []*discordgo.Member
	for i := range welcome.CatchUpLimit + 5 {
		members = append(members, f.member(strconv.Itoa(100+i)))
	}
	f.Send(guildCreate(members...))
	if n := len(f.grants()); n != welcome.CatchUpLimit {
		t.Fatalf("granted %d", n)
	}
}

func registered(t *testing.T, mode config.Mode) *discordgo.ApplicationCommand {
	t.Helper()
	f := setup(t, bottest.Options{Cfg: config.App{Mode: mode}})
	if err := f.Router.RegisterCommands(f.Discord, "app"); err != nil {
		t.Fatal(err)
	}
	cmds := f.Discord.CallsTo("ApplicationCommandBulkOverwrite")[0].Args[2].([]*discordgo.ApplicationCommand)
	for _, c := range cmds {
		if c.Name == "simulate-join" {
			return c
		}
	}
	return nil
}

func TestSimulateJoinIsRegisteredOnlyOutsideProduction(t *testing.T) {
	if registered(t, config.ModeProduction) != nil {
		t.Fatal("/simulate-join must never be registered in production")
	}
	for _, mode := range []config.Mode{config.ModeNon, config.ModeLocal} {
		c := registered(t, mode)
		if c == nil {
			t.Fatalf("%s: not registered", mode)
		}
		if c.DefaultMemberPermissions == nil || *c.DefaultMemberPermissions != discordgo.PermissionManageGuild {
			t.Fatalf("%s: permissions %v", mode, c.DefaultMemberPermissions)
		}
	}
}

func simulate(f fixture, m *discordgo.Member) {
	f.t.Helper()
	f.Send(&discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "i",
		GuildID: "1",
		Type:    discordgo.InteractionApplicationCommand,
		Data:    discordgo.ApplicationCommandInteractionData{Name: "simulate-join"},
		Member:  m,
	}})
}

// reply returns the text of the last ephemeral answer, checking that the
// command deferred first.
func reply(t *testing.T, f fixture) string {
	t.Helper()
	first := f.Discord.CallsTo("InteractionRespond")
	edits := f.Discord.CallsTo("InteractionResponseEdit")
	if len(first) == 0 || len(edits) == 0 {
		t.Fatalf("calls %+v", f.Discord.Calls)
	}
	resp := first[len(first)-1].Args[1].(*discordgo.InteractionResponse)
	if resp.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource ||
		resp.Data.Flags != discordgo.MessageFlagsEphemeral {
		t.Fatalf("response %+v", resp)
	}
	return *edits[len(edits)-1].Args[1].(*discordgo.WebhookEdit).Content
}

func TestSimulateJoinRunsThePipelineEveryTime(t *testing.T) {
	f := setup(t, bottest.Options{Cfg: config.App{Mode: config.ModeNon}})
	invoker := f.member("5", "20")
	invoker.GuildID = "" // Discord omits it on the interaction's member.
	invoker.JoinedAt = f.Now().Add(-24 * time.Hour)
	if err := f.store.MarkRolesGranted(context.Background(), "1", "5", f.Now()); err != nil {
		t.Fatal(err)
	}

	simulate(f, invoker)
	simulate(f, invoker)

	if len(f.posts()) != 2 || f.posts()[0].Content != "Hey <@5>, welcome to Blazes!" {
		t.Fatalf("posts %+v", f.posts())
	}
	wantGrants(t, f, "5:21", "5:21")
	got := reply(t, f)
	for _, want := range []string{"<#10>", "Added: <@&21>", "Already had: <@&20>"} {
		if !strings.Contains(got, want) {
			t.Errorf("reply %q lacks %q", got, want)
		}
	}
}

func TestSimulateJoinReportsFailuresAndUnconfiguredGuild(t *testing.T) {
	f := setup(t, bottest.Options{Cfg: config.App{Mode: config.ModeNon}})
	f.Discord.Errs = map[string]error{
		"ChannelMessageSendComplex": errors.New("nope"),
		"GuildMemberRoleAdd":        errors.New("nope"),
	}
	simulate(f, f.member("5"))
	got := reply(t, f)
	for _, want := range []string{"Welcome message failed", "Failed to add: <@&20>, <@&21>"} {
		if !strings.Contains(got, want) {
			t.Errorf("reply %q lacks %q", got, want)
		}
	}

	off := setup(t, bottest.Options{Cfg: config.App{Mode: config.ModeNon}, GuildsJSON: `{"guilds":{}}`})
	simulate(off, off.member("5"))
	if got := reply(t, off); !strings.Contains(got, "not configured") {
		t.Fatalf("reply %q", got)
	}
}

func TestInitNeedsADatabase(t *testing.T) {
	d := setup(t, bottest.Options{}).Deps
	d.DB = nil
	if err := welcome.New().Init(bot.NewRouter(d.Cfg, d.Log), d); err == nil {
		t.Fatal("expected error")
	}
}

func chunk(members ...*discordgo.Member) *discordgo.GuildMembersChunk {
	return &discordgo.GuildMembersChunk{GuildID: "1", Members: members, ChunkCount: 1}
}

// In large guilds GuildCreate carries only some members; the rest arrive in
// chunks after it.
func TestCatchUpCoversMembersArrivingInChunks(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Send(guildCreate(f.member("5")))
	f.Send(chunk(f.member("5"), f.member("6", "20")))

	wantGrants(t, f, "5:20", "5:21", "6:21")
	if len(f.posts()) != 0 {
		t.Fatal("catch-up must not post")
	}
}

func TestCatchUpLimitIsSharedAcrossOneGuildLoad(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"welcome":{"auto_role_ids":["20"]}}}}`})
	batch := func(from, n int) (out []*discordgo.Member) {
		for i := range n {
			out = append(out, f.member(strconv.Itoa(from+i)))
		}
		return out
	}
	f.Send(guildCreate(batch(100, welcome.CatchUpLimit-1)...))
	f.Send(chunk(batch(1000, 5)...))
	if n := len(f.grants()); n != welcome.CatchUpLimit {
		t.Fatalf("granted %d", n)
	}
	// The next load has a fresh allowance for the ones left over.
	f.Send(guildCreate())
	f.Send(chunk(batch(1000, 5)...))
	if n := len(f.grants()); n != welcome.CatchUpLimit+4 {
		t.Fatalf("granted %d", n)
	}
}

func TestEventsWithoutAGuildAreIgnored(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"":{"welcome":{"channel_id":"10","auto_role_ids":["20"]}}}}`})
	m := f.member("5")
	m.GuildID = ""
	f.join(m)
	f.update(m)
	f.Send(&discordgo.GuildMembersChunk{Members: []*discordgo.Member{m}})
	if len(f.Discord.Calls) != 0 {
		t.Fatalf("calls %+v", f.Discord.Calls)
	}
}

// Members who joined long ago and lack the role predate auto-roles or had it
// removed on purpose; a restart must not hand it to them.
func TestCatchUpSkipsLongStandingMembers(t *testing.T) {
	f := setup(t, bottest.Options{})
	old := f.member("5")
	old.JoinedAt = f.Now().Add(-welcome.CatchUpWindow - time.Minute)
	unknown := f.member("6")
	unknown.JoinedAt = time.Time{}
	recent := f.member("7")
	recent.JoinedAt = f.Now().Add(-time.Hour)

	f.Send(guildCreate(old, unknown, recent))
	wantGrants(t, f, "7:20", "7:21")
}

func refuse(status int) map[string]error {
	return map[string]error{"GuildMemberRoleAdd": &discordgo.RESTError{
		Response: &http.Response{StatusCode: status},
	}}
}

// A role that is gone must not keep the grant open, or a restart would re-add
// the other roles a moderator removed.
func TestPermanentRoleFailureIsRecorded(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = refuse(http.StatusNotFound)
	m := f.member("5")
	f.join(m)
	f.Discord.Errs = nil
	f.Discord.Reset()

	f.update(f.member("5"))
	f.Send(guildCreate(f.member("5")))
	wantGrants(t, f)
}

// A missing permission or a role above the bot's is put right by hand, so the
// member is still owed the roles.
func TestForbiddenGrantIsRetriedByCatchUp(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = refuse(http.StatusForbidden)
	m := f.member("5")
	f.join(m)
	if r, _, _ := f.store.Get(context.Background(), "1", "5"); !r.RolesGrantedAt.IsZero() {
		t.Fatalf("roles_granted_at %v", r.RolesGrantedAt)
	}
	f.Discord.Errs = nil
	f.Discord.Reset()

	// Nickname and role edits must not retry: one of them may be a moderator
	// removing a role that did go through.
	f.update(f.member("5"))
	wantGrants(t, f)

	f.Send(guildCreate(f.member("5")))
	wantGrants(t, f, "5:20", "5:21")
	if r, _, _ := f.store.Get(context.Background(), "1", "5"); r.RolesGrantedAt.IsZero() {
		t.Fatal("grant not recorded after the retry")
	}
	if len(f.posts()) != 0 {
		t.Fatalf("welcomed again: %+v", f.posts())
	}
}

func TestTransientRoleFailureIsRetried(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"GuildMemberRoleAdd": errors.New("connection reset")}
	f.join(f.member("5"))
	f.Discord.Errs = nil
	f.Discord.Reset()

	f.update(f.member("5"))
	wantGrants(t, f, "5:20", "5:21")
}

func TestWelcomeCarriesTheBanner(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.join(f.member("5"))
	f.join(f.member("6"))

	posts := f.posts()
	if len(posts) != 2 {
		t.Fatalf("posts %d", len(posts))
	}
	for _, msg := range posts {
		if len(msg.Files) != 1 || msg.Files[0].Name != "banner-welcome.jpg" || msg.Files[0].ContentType != "image/jpeg" {
			t.Fatalf("files %+v", msg.Files)
		}
		want := []*discordgo.MessageEmbed{{
			Color: 0x5CE1E6,
			Image: &discordgo.MessageEmbedImage{URL: "attachment://banner-welcome.jpg"},
		}}
		if !reflect.DeepEqual(msg.Embeds, want) {
			t.Fatalf("embeds %+v", msg.Embeds)
		}
		// Reading every post's file also proves each one got a fresh reader.
		img, err := jpeg.Decode(msg.Files[0].Reader)
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size.X != 1280 || size.Y != 720 {
			t.Fatalf("banner is %v", size)
		}
	}
}

// refusesFiles is a channel where the bot may talk but not attach files.
type refusesFiles struct{ bot.Discord }

func (d refusesFiles) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, o ...discordgo.RequestOption) (*discordgo.Message, error) {
	msg, err := d.Discord.ChannelMessageSendComplex(channelID, data, o...)
	if len(data.Files) > 0 {
		return nil, &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}}
	}
	return msg, err
}

type withoutAttachPermission struct{ bot.Module }

func (m withoutAttachPermission) Init(r *bot.Router, d bot.Deps) error {
	d.Discord = refusesFiles{d.Discord}
	return m.Module.Init(r, d)
}

func TestRefusedBannerStillPostsTheWelcome(t *testing.T) {
	store := newMemStore()
	gw := bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: guilds},
		withoutAttachPermission{welcome.New(welcome.WithStore(store))})
	f := fixture{Gateway: gw, t: t, store: store}
	f.join(f.member("5"))

	posts := f.posts()
	if len(posts) != 2 {
		t.Fatalf("posts %d", len(posts))
	}
	plain := posts[1]
	if len(plain.Files) != 0 || len(plain.Embeds) != 0 {
		t.Fatalf("retry still carries the banner: %+v", plain)
	}
	if plain.Content != posts[0].Content || !reflect.DeepEqual(plain.AllowedMentions, posts[0].AllowedMentions) {
		t.Fatalf("retry changed the message: %+v", plain)
	}
	if r, _, _ := store.Get(context.Background(), "1", "5"); r.WelcomedAt.IsZero() {
		t.Fatal("the plain welcome was not recorded")
	}
}

// An unknown outcome may have posted, so sending again could welcome twice.
func TestBannerPostIsNotRetriedOnATransientFailure(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": errors.New("connection reset")}
	f.join(f.member("5"))
	if len(f.posts()) != 1 {
		t.Fatalf("posts %d", len(f.posts()))
	}
}

func TestTransientPostFailureIsNotPostedTwice(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": errors.New("timeout")}
	m := f.member("5")
	f.join(m)
	f.Discord.Errs = nil
	f.join(m)
	if len(f.posts()) != 1 {
		t.Fatalf("the first send may have landed; posts %d", len(f.posts()))
	}
}

func TestUpdateDoesNotRegrantAfterARejoinTheBotMissed(t *testing.T) {
	f := setup(t, bottest.Options{})
	earlier := f.Now().Add(-48 * time.Hour)
	if _, err := f.store.ClaimWelcome(context.Background(), "1", "5", earlier, earlier); err != nil {
		t.Fatal(err)
	}
	m := f.member("5", "20") // A moderator removed auto-role 21 after the rejoin.
	m.JoinedAt = f.Now().Add(-time.Hour)
	f.update(m)
	wantGrants(t, f)
}

func TestUpdateDoesNotGrantMembersWelcomedBeforeAutoRoles(t *testing.T) {
	f := setup(t, bottest.Options{})
	joined := f.Now().Add(-welcome.CatchUpWindow - time.Hour)
	if _, err := f.store.ClaimWelcome(context.Background(), "1", "5", joined, joined); err != nil {
		t.Fatal(err)
	}
	m := f.member("5")
	m.JoinedAt = joined
	f.update(m)
	wantGrants(t, f)
}

// refusesRole is a guild where one role is above the bot's.
type refusesRole struct {
	bot.Discord
	role string
}

func (d refusesRole) GuildMemberRoleAdd(guildID, userID, roleID string, o ...discordgo.RequestOption) error {
	err := d.Discord.GuildMemberRoleAdd(guildID, userID, roleID, o...)
	if roleID == d.role {
		return &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}}
	}
	return err
}

type withRefusedRole struct {
	bot.Module
	role string
}

func (m withRefusedRole) Init(r *bot.Router, d bot.Deps) error {
	d.Discord = refusesRole{d.Discord, m.role}
	return m.Module.Init(r, d)
}

// Retrying the refused role would also put back the one that went through.
func TestPartlyRefusedGrantDoesNotRestoreARemovedRole(t *testing.T) {
	store := newMemStore()
	gw := bottest.NewGatewayWith(t, bottest.Options{GuildsJSON: guilds},
		withRefusedRole{welcome.New(welcome.WithStore(store)), "21"})
	f := fixture{Gateway: gw, t: t, store: store}
	f.join(f.member("5"))
	wantGrants(t, f, "5:20", "5:21")
	f.Discord.Reset()

	// A moderator has since taken role 20 away.
	f.Send(guildCreate(f.member("5")))
	wantGrants(t, f)
}

func TestRefusedOnlyRoleIsRetried(t *testing.T) {
	f := setup(t, bottest.Options{GuildsJSON: `{"guilds":{"1":{"welcome":{"auto_role_ids":["20"]}}}}`})
	f.Discord.Errs = refuse(http.StatusForbidden)
	f.join(f.member("5"))
	f.Discord.Errs = nil
	f.Discord.Reset()

	f.Send(guildCreate(f.member("5")))
	wantGrants(t, f, "5:20")
}
