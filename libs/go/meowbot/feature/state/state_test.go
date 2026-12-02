package state

import (
	"context"
	"database/sql"
	"errors"
	"libs/go/meowbot/feature/db"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helper to get a *string
func strPtr(s string) *string { return &s }

// stubDB empties the cache and replaces both DB calls, returning the streaks
// that get persisted.
func stubDB(t *testing.T, get func(guildID string) (*db.GuildStreak, error)) *[]db.GuildStreak {
	t.Helper()
	guilds = make(map[string]*guild)

	prevGet, prevUpsert := getGuildStreak, upsertGuildStreak
	t.Cleanup(func() { getGuildStreak, upsertGuildStreak = prevGet, prevUpsert })

	var saved []db.GuildStreak
	var savedMu sync.Mutex
	getGuildStreak = func(_ context.Context, guildID string) (*db.GuildStreak, error) {
		return get(guildID)
	}
	upsertGuildStreak = func(_ context.Context, streak db.GuildStreak) error {
		savedMu.Lock()
		defer savedMu.Unlock()
		saved = append(saved, streak)
		return nil
	}
	return &saved
}

func noRow(string) (*db.GuildStreak, error) { return nil, sql.ErrNoRows }

func TestDeref(t *testing.T) {
	assert.Equal(t, "", deref(nil))
	assert.Equal(t, "foo", deref(strPtr("foo")))
}

func TestGet_LoadsOnceAndReturnsACopy(t *testing.T) {
	loads := 0
	stubDB(t, func(guildID string) (*db.GuildStreak, error) {
		loads++
		assert.Equal(t, "g1", guildID)
		return &db.GuildStreak{
			GuildID:         "g1",
			MeowCount:       5,
			LastUserID:      strPtr("u3"),
			HighScore:       10,
			HighScoreUserID: strPtr("u4"),
		}, nil
	})
	want := GuildState{MeowCount: 5, LastUserID: "u3", HighScore: 10, HighScoreUserID: "u4"}

	first, err := Get(context.Background(), "g1")
	require.NoError(t, err)
	assert.Equal(t, want, first)

	first.MeowCount = 99
	second, err := Get(context.Background(), "g1")
	require.NoError(t, err)
	assert.Equal(t, want, second)
	assert.Equal(t, 1, loads)
}

func TestGet_NoRowIsFreshState(t *testing.T) {
	stubDB(t, noRow)

	gs, err := Get(context.Background(), "g2")
	assert.NoError(t, err)
	assert.Equal(t, GuildState{}, gs)
}

func TestUpdate_FailedLoadChangesNothingAndIsRetried(t *testing.T) {
	loadErr := errors.New("boom")
	saved := stubDB(t, func(string) (*db.GuildStreak, error) {
		if loadErr != nil {
			return nil, loadErr
		}
		return &db.GuildStreak{HighScore: 50}, nil
	})

	err := Update(context.Background(), "g3", func(*GuildState) { t.Fatal("change must not run") })
	assert.ErrorIs(t, err, ErrLoad)
	assert.ErrorIs(t, err, loadErr)
	assert.Empty(t, *saved)

	loadErr = nil
	gs, err := Get(context.Background(), "g3")
	require.NoError(t, err)
	assert.Equal(t, 50, gs.HighScore)
}

func TestUpdate_PersistsReset(t *testing.T) {
	saved := stubDB(t, func(string) (*db.GuildStreak, error) {
		return &db.GuildStreak{MeowCount: 9, LastUserID: strPtr("u5"), HighScore: 12, HighScoreUserID: strPtr("u6")}, nil
	})

	require.NoError(t, Update(context.Background(), "g4", (*GuildState).Reset))

	assert.Equal(t, []db.GuildStreak{{
		GuildID:         "g4",
		LastUserID:      strPtr(""),
		HighScore:       12,
		HighScoreUserID: strPtr("u6"),
	}}, *saved)
}

func TestUpdate_PersistFailureIsNotALoadFailure(t *testing.T) {
	stubDB(t, noRow)
	upsertGuildStreak = func(context.Context, db.GuildStreak) error { return errors.New("boom") }

	err := Update(context.Background(), "g5", func(gs *GuildState) { gs.MeowCount++ })
	assert.Error(t, err)
	assert.NotErrorIs(t, err, ErrLoad)
}

func TestUpdate_ConcurrentChangesPersistInOrder(t *testing.T) {
	saved := stubDB(t, noRow)

	const n = 100
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, Update(context.Background(), "g6", func(gs *GuildState) { gs.MeowCount++ }))
		}()
	}
	wg.Wait()

	require.Len(t, *saved, n)
	for i, streak := range *saved {
		assert.Equal(t, i+1, streak.MeowCount)
	}
}

func TestUpdate_SlowGuildDoesNotBlockOthers(t *testing.T) {
	loading, release := make(chan struct{}), make(chan struct{})
	stubDB(t, func(guildID string) (*db.GuildStreak, error) {
		if guildID == "slow" {
			close(loading)
			<-release
		}
		return nil, sql.ErrNoRows
	})

	slow := make(chan error)
	go func() { slow <- Update(context.Background(), "slow", (*GuildState).Reset) }()
	<-loading

	fast := make(chan error)
	go func() { fast <- Update(context.Background(), "fast", (*GuildState).Reset) }()
	select {
	case err := <-fast:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Error("another guild's slow DB read blocked this one")
	}

	close(release)
	assert.NoError(t, <-slow)
}
