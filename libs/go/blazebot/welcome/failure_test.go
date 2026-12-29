package welcome_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bottest"
	"libs/go/blazebot/config"
	"libs/go/blazebot/welcome"
)

var errDown = errors.New("database down")

// failingStore fails its next `failures` calls, then behaves; negative means
// it never recovers.
type failingStore struct {
	*memStore
	failures int
}

func (s *failingStore) fail() error {
	if s.failures == 0 {
		return nil
	}
	s.failures--
	return errDown
}

func (s *failingStore) Get(ctx context.Context, g, u string) (welcome.Record, bool, error) {
	if err := s.fail(); err != nil {
		return welcome.Record{}, false, err
	}
	return s.memStore.Get(ctx, g, u)
}

func (s *failingStore) ClaimWelcome(ctx context.Context, g, u string, since, at time.Time) (bool, error) {
	if err := s.fail(); err != nil {
		return false, err
	}
	return s.memStore.ClaimWelcome(ctx, g, u, since, at)
}

func (s *failingStore) Delete(ctx context.Context, g, u string) error {
	if err := s.fail(); err != nil {
		return err
	}
	return s.memStore.Delete(ctx, g, u)
}

func setupFailing(t *testing.T, o bottest.Options, failures int) fixture {
	t.Helper()
	if o.GuildsJSON == "" {
		o.GuildsJSON = guilds
	}
	s := &failingStore{memStore: newMemStore(), failures: failures}
	gw := bottest.NewGatewayWith(t, o, welcome.New(welcome.WithStore(s)))
	return fixture{Gateway: gw, t: t, store: s.memStore}
}

// Without the record there is no telling whether the member was already
// welcomed, or had a role taken away, so doing nothing is the only safe answer.
func TestUnreadableRecordsChangeNothing(t *testing.T) {
	f := setupFailing(t, bottest.Options{}, -1)
	f.join(f.member("5"))
	f.update(f.member("5"))
	screened := f.member("6")
	f.Send(&discordgo.GuildMemberUpdate{Member: screened, BeforeUpdate: &discordgo.Member{Pending: true}})

	if len(f.posts()) != 0 {
		t.Fatalf("posts %+v", f.posts())
	}
	wantGrants(t, f)
}

func TestCatchUpStopsAtTheFirstUnreadableRecord(t *testing.T) {
	f := setupFailing(t, bottest.Options{}, 1)
	f.Send(guildCreate(f.member("5"), f.member("6")))
	wantGrants(t, f)
}

func TestCatchUpStopsWhenShuttingDown(t *testing.T) {
	f := setup(t, bottest.Options{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.Router.Dispatch(ctx, chunk(f.member("5")))
	wantGrants(t, f)
}

// A 5xx says nothing about whether the message was created, unlike a refusal.
func TestServerErrorPostingIsNotSentAgain(t *testing.T) {
	f := setup(t, bottest.Options{})
	f.Discord.Errs = map[string]error{"ChannelMessageSendComplex": &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusBadGateway},
	}}
	m := f.member("5")
	f.join(m)
	f.Discord.Errs = nil
	f.join(m)
	if len(f.posts()) != 1 {
		t.Fatalf("posts %d", len(f.posts()))
	}
}

func TestSimulateJoinReportsWhatWasNotDone(t *testing.T) {
	for _, tc := range []struct {
		name, section string
		pending       bool
		want          []string
	}{
		{
			name:    "no auto-roles",
			section: `{"channel_id":"10"}`,
			want:    []string{"posted in <#10>", "- No auto-roles configured."},
		},
		{
			name:    "no channel, still screening",
			section: `{"auto_role_ids":["20"]}`,
			pending: true,
			want:    []string{"- No welcome channel configured.", "wait until you pass the rules screening"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, bottest.Options{
				Cfg:        config.App{Mode: config.ModeNon},
				GuildsJSON: `{"guilds":{"1":{"welcome":` + tc.section + `}}}`,
			})
			m := f.member("5")
			m.Pending = tc.pending
			simulate(f, m)

			got := reply(t, f)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("reply %q lacks %q", got, want)
				}
			}
			wantGrants(t, f)
		})
	}
}

func TestSimulateJoinStopsIfTheRecordCannotBeReset(t *testing.T) {
	f := setupFailing(t, bottest.Options{Cfg: config.App{Mode: config.ModeNon}}, 1)
	simulate(f, f.member("5"))
	if got := reply(t, f); !strings.Contains(got, "Could not reset your record") {
		t.Fatalf("reply %q", got)
	}
	if len(f.posts()) != 0 {
		t.Fatal("posted after the reset failed")
	}
	wantGrants(t, f)
}
