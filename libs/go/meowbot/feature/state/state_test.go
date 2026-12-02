package state

import (
	"context"
	"database/sql"
	"errors"
	"libs/go/meowbot/feature/db"
	"testing"

	"github.com/stretchr/testify/assert"
)

// helper to get a *string
func strPtr(s string) *string { return &s }

func TestDeref(t *testing.T) {
	assert.Equal(t, "", deref(nil))
	assert.Equal(t, "foo", deref(strPtr("foo")))
}

func TestGetOrCreate_CachesState(t *testing.T) {
	// ensure fresh store
	store = make(map[string]*GuildState)

	// stub out DB call that should never be called
	getGuildStreak = func(ctx context.Context, guildID string) (*db.GuildStreak, error) {
		t.Fatal("getGuildStreak should not be called when state already exists")
		return nil, nil
	}

	// pre-populate
	expected := &GuildState{MeowCount: 42, LastUserID: "u", HighScore: 7, HighScoreUserID: "u2"}
	store["g1"] = expected

	gs, err := GetOrCreate(context.Background(), "g1")
	assert.NoError(t, err)
	assert.Same(t, expected, gs)
}

func TestGetOrCreate_LoadsFromDB(t *testing.T) {
	// clear store
	store = make(map[string]*GuildState)

	// stub DB call
	getGuildStreak = func(_ context.Context, guildID string) (*db.GuildStreak, error) {
		assert.Equal(t, "g2", guildID)
		return &db.GuildStreak{
			GuildID:         "g2",
			MeowCount:       5,
			LastUserID:      strPtr("u3"),
			HighScore:       10,
			HighScoreUserID: strPtr("u4"),
		}, nil
	}

	gs, err := GetOrCreate(context.Background(), "g2")
	assert.NoError(t, err)
	assert.NotNil(t, gs)
	assert.Equal(t, 5, gs.MeowCount)
	assert.Equal(t, "u3", gs.LastUserID)
	assert.Equal(t, 10, gs.HighScore)
	assert.Equal(t, "u4", gs.HighScoreUserID)
}

func TestGetOrCreate_DBErrorIsNotCached(t *testing.T) {
	store = make(map[string]*GuildState)

	getGuildStreak = func(_ context.Context, guildID string) (*db.GuildStreak, error) {
		return nil, errors.New("boom")
	}

	gs, err := GetOrCreate(context.Background(), "g3")
	assert.Error(t, err)
	assert.Nil(t, gs)
	assert.NotContains(t, store, "g3")
}

func TestGetOrCreate_NoRowIsFreshState(t *testing.T) {
	store = make(map[string]*GuildState)

	getGuildStreak = func(_ context.Context, guildID string) (*db.GuildStreak, error) {
		return nil, sql.ErrNoRows
	}

	gs, err := GetOrCreate(context.Background(), "g5")
	assert.NoError(t, err)
	assert.Equal(t, &GuildState{}, gs)
	assert.Same(t, gs, store["g5"])
}

func TestReset(t *testing.T) {
	store = make(map[string]*GuildState)
	store["g4"] = &GuildState{MeowCount: 9, LastUserID: "u5", HighScore: 12, HighScoreUserID: "u6"}
	var saved db.GuildStreak
	upsertGuildStreak = func(_ context.Context, streak db.GuildStreak) error {
		saved = streak
		return nil
	}

	assert.NoError(t, Reset(context.Background(), "g4"))
	assert.Equal(t, db.GuildStreak{
		GuildID:         "g4",
		LastUserID:      strPtr(""),
		HighScore:       12,
		HighScoreUserID: strPtr("u6"),
	}, saved)
	gs := store["g4"]
	assert.Equal(t, 0, gs.MeowCount)
	assert.Equal(t, "", gs.LastUserID)
}
