package levels

import (
	"slices"
	"testing"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

var testTiers = []tier{
	{Level: 5, RoleID: "spark"},
	{Level: 10, RoleID: "ember"},
	{Level: 20, RoleID: "flame"},
}

func TestTopTier(t *testing.T) {
	for _, c := range []struct {
		name  string
		tiers []tier
		level int
		want  tier
		ok    bool
	}{
		{"no tiers", nil, 100, tier{}, false},
		{"below first", testTiers, 4, tier{}, false},
		{"exactly on a tier", testTiers, 10, tier{Level: 10, RoleID: "ember"}, true},
		{"between tiers", testTiers, 19, tier{Level: 10, RoleID: "ember"}, true},
		{"above last", testTiers, 25, tier{Level: 20, RoleID: "flame"}, true},
		{"tier without a role", []tier{{Level: 1}, {Level: 5, RoleID: "spark"}}, 1, tier{}, false},
	} {
		got, ok := topTier(c.tiers, c.level)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: topTier(level %d) = %+v, %t; want %+v, %t", c.name, c.level, got, ok, c.want, c.ok)
		}
	}
}

func TestTierChanges(t *testing.T) {
	shared := []tier{{Level: 5, RoleID: "a"}, {Level: 10, RoleID: "b"}, {Level: 20, RoleID: "a"}}
	sharedLow := []tier{{Level: 5, RoleID: "a"}, {Level: 10, RoleID: "a"}, {Level: 20, RoleID: "b"}}
	for _, c := range []struct {
		name       string
		tiers      []tier
		stack      bool
		level      int
		held       []string
		wantAdd    []string
		wantRemove []string
	}{
		{"no tiers", nil, false, 10, []string{"spark"}, nil, nil},
		{"below first tier keeps held role", testTiers, false, 4, []string{"spark"}, nil, nil},
		{"exactly on first tier", testTiers, false, 5, nil, []string{"spark"}, nil},
		{"between tiers without a role", testTiers, false, 7, nil, []string{"spark"}, nil},
		{"exactly on second tier", testTiers, false, 10, nil, []string{"ember"}, nil},
		{"between tiers replaces old tier", testTiers, false, 15, []string{"spark"}, []string{"ember"}, []string{"spark"}},
		{"above last tier replaces lower tiers", testTiers, false, 25, []string{"spark", "ember"}, []string{"flame"}, []string{"spark", "ember"}},
		{"already has right role", testTiers, false, 15, []string{"ember"}, nil, nil},
		{"already has right role and wrong role", testTiers, false, 15, []string{"ember", "moderator"}, nil, nil},
		{"wrong role is left alone", testTiers, false, 15, []string{"moderator"}, []string{"ember"}, nil},
		{"stacked grants every reached tier", testTiers, true, 15, nil, []string{"spark", "ember"}, nil},
		{"stacked keeps already held tier", testTiers, true, 15, []string{"spark"}, []string{"ember"}, nil},
		{"stacked with every tier held changes nothing", testTiers, true, 25, []string{"spark", "ember", "flame"}, nil, nil},
		{"held tier above level stands in for reached", testTiers, false, 10, []string{"flame"}, nil, nil},
		{"held tier above level removes reached tier", testTiers, false, 10, []string{"spark", "flame"}, nil, []string{"spark"}},
		{"stacked keeps tier above level", testTiers, true, 10, []string{"flame"}, []string{"spark", "ember"}, nil},
		{"lower shared role is not treated as higher", shared, false, 10, []string{"a"}, []string{"b"}, []string{"a"}},
		{"stacked grants a shared role once", shared, true, 20, nil, []string{"a", "b"}, nil},
		{"takes a role shared by two lower tiers once", sharedLow, false, 20, []string{"a"}, []string{"b"}, []string{"a"}},
	} {
		add, remove := tierChanges(c.tiers, c.stack, c.level, c.held)
		if !slices.Equal(add, c.wantAdd) || !slices.Equal(remove, c.wantRemove) {
			t.Errorf("%s: tierChanges(level %d, held %v, stack %t) = add %v, remove %v; want add %v, remove %v",
				c.name, c.level, c.held, c.stack, add, remove, c.wantAdd, c.wantRemove)
		}
	}
}

func TestGrouped(t *testing.T) {
	for _, c := range []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{7, "7"},
		{999, "999"},
		{1000, "1,000"},
		{12345, "12,345"},
		{999999, "999,999"},
		{1000000, "1,000,000"},
		{1234567890, "1,234,567,890"},
	} {
		if got := grouped(c.n); got != c.want {
			t.Errorf("grouped(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestLabel(t *testing.T) {
	state := discordgo.NewState()
	if err := state.GuildAdd(&discordgo.Guild{ID: "g", Members: []*discordgo.Member{
		{User: &discordgo.User{ID: "u"}},
	}}); err != nil {
		t.Fatal(err)
	}
	m := &module{d: bot.Deps{State: state}}

	for _, c := range []struct {
		name   string
		member Member
		want   string
	}{
		{"cached member is mentioned by id", Member{UserID: "u", Username: "imported_name"}, "<@u>"},
		{"uncached member shows imported username", Member{UserID: "gone", Username: "old_name"}, `old\_name`},
		{"uncached plain username", Member{UserID: "gone", Username: "alice"}, "alice"},
		{"uncached member without username falls back to id", Member{UserID: "gone"}, "<@gone>"},
	} {
		if got := m.label("g", c.member); got != c.want {
			t.Errorf("%s: label(%+v) = %q, want %q", c.name, c.member, got, c.want)
		}
	}
	if got := m.label("other", Member{UserID: "u", Username: "imported_name"}); got != `imported\_name` {
		t.Errorf("member cached in another guild: label = %q, want %q", got, `imported\_name`)
	}
}
