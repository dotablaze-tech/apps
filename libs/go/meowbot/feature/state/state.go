package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"libs/go/meowbot/feature/db"
	"sync"
)

type GuildState struct {
	MeowCount       int
	LastUserID      string
	HighScore       int
	HighScoreUserID string
}

// Reset ends the current streak and keeps the high score.
func (gs *GuildState) Reset() {
	gs.MeowCount = 0
	gs.LastUserID = ""
}

// ErrLoad means the stored streak could not be read, so nothing was changed.
var ErrLoad = errors.New("load guild streak")

type guild struct {
	// mu stays held across this guild's DB calls so that writes land in the
	// same order as the changes that produced them.
	mu     sync.Mutex
	loaded bool
	streak GuildState
}

var (
	getGuildStreak = func(ctx context.Context, guildID string) (*db.GuildStreak, error) {
		return db.GetGuildStreak(ctx, db.DB, guildID)
	}
	upsertGuildStreak = func(ctx context.Context, streak db.GuildStreak) error {
		return db.UpsertGuildStreak(ctx, db.DB, streak)
	}

	// mu guards only the map and is never held across I/O, so one guild's slow
	// DB call cannot stall the others.
	mu     sync.Mutex
	guilds = make(map[string]*guild)
)

// Get returns a copy of the guild's streak.
func Get(ctx context.Context, guildID string) (GuildState, error) {
	g, err := lockGuild(ctx, guildID)
	if err != nil {
		return GuildState{}, err
	}
	defer g.mu.Unlock()
	return g.streak, nil
}

// Update gives change exclusive access to the guild's streak and persists the
// result before the guild's next Update can start. change must not retain the
// pointer, and must not call Discord because every event for the guild waits.
//
// An error wrapping ErrLoad means change never ran. Any other error means the
// change is applied in memory but was not persisted.
func Update(ctx context.Context, guildID string, change func(*GuildState)) error {
	g, err := lockGuild(ctx, guildID)
	if err != nil {
		return err
	}
	defer g.mu.Unlock()

	change(&g.streak)

	lastUserID, highScoreUserID := g.streak.LastUserID, g.streak.HighScoreUserID
	return upsertGuildStreak(ctx, db.GuildStreak{
		GuildID:         guildID,
		MeowCount:       g.streak.MeowCount,
		LastUserID:      &lastUserID,
		HighScore:       g.streak.HighScore,
		HighScoreUserID: &highScoreUserID,
	})
}

// lockGuild returns the guild loaded and locked; the caller must unlock it.
func lockGuild(ctx context.Context, guildID string) (*guild, error) {
	mu.Lock()
	g, ok := guilds[guildID]
	if !ok {
		g = &guild{}
		guilds[guildID] = g
	}
	mu.Unlock()

	g.mu.Lock()
	if g.loaded {
		return g, nil
	}

	row, err := getGuildStreak(ctx, guildID)
	if errors.Is(err, sql.ErrNoRows) {
		row = &db.GuildStreak{}
	} else if err != nil {
		// Caching a zero state here would later overwrite the stored high score.
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: %w", ErrLoad, err)
	}

	g.streak = GuildState{
		MeowCount:       row.MeowCount,
		LastUserID:      deref(row.LastUserID),
		HighScore:       row.HighScore,
		HighScoreUserID: deref(row.HighScoreUserID),
	}
	g.loaded = true
	return g, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
