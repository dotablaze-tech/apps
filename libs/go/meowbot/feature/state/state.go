package state

import (
	"context"
	"database/sql"
	"errors"
	"libs/go/meowbot/feature/db"
	"sync"
)

type GuildState struct {
	MeowCount       int
	LastUserID      string
	HighScore       int
	HighScoreUserID string
}

var (
	getGuildStreak = func(ctx context.Context, guildID string) (*db.GuildStreak, error) {
		return db.GetGuildStreak(ctx, db.DB, guildID)
	}
	upsertGuildStreak = func(ctx context.Context, streak db.GuildStreak) error {
		return db.UpsertGuildStreak(ctx, db.DB, streak)
	}

	mu    sync.Mutex
	store = make(map[string]*GuildState)
)

func GetOrCreate(ctx context.Context, guildID string) (*GuildState, error) {
	mu.Lock()
	defer mu.Unlock()

	if gs, ok := store[guildID]; ok {
		return gs, nil
	}

	dbStreak, err := getGuildStreak(ctx, guildID)
	if errors.Is(err, sql.ErrNoRows) {
		dbStreak = &db.GuildStreak{}
	} else if err != nil {
		// Caching a zero state here would later overwrite the stored high score.
		return nil, err
	}

	gs := &GuildState{
		MeowCount:       dbStreak.MeowCount,
		LastUserID:      deref(dbStreak.LastUserID),
		HighScore:       dbStreak.HighScore,
		HighScoreUserID: deref(dbStreak.HighScoreUserID),
	}
	store[guildID] = gs
	return gs, nil
}

// Reset ends the guild's current streak. It is persisted so that a restart
// cannot revive it.
func Reset(ctx context.Context, guildID string) error {
	mu.Lock()
	gs, ok := store[guildID]
	if !ok {
		mu.Unlock()
		return nil
	}
	gs.MeowCount = 0
	gs.LastUserID = ""
	highScore, highScoreUserID := gs.HighScore, gs.HighScoreUserID
	mu.Unlock()

	lastUserID := ""
	return upsertGuildStreak(ctx, db.GuildStreak{
		GuildID:         guildID,
		LastUserID:      &lastUserID,
		HighScore:       highScore,
		HighScoreUserID: &highScoreUserID,
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
