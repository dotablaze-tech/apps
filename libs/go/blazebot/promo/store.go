package promo

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Store keeps opt-outs and when each member was last posted.
type Store interface {
	// Claim records a post at the given time and reports true, unless the
	// member opted out or was posted less than the cooldown before. It is
	// atomic, so of several concurrent claims only one succeeds.
	Claim(ctx context.Context, guildID, userID string, at time.Time) (bool, error)
	// Release undoes the claim made at the given time, and only that one.
	Release(ctx context.Context, guildID, userID string, at time.Time) error
	SetOptOut(ctx context.Context, guildID, userID string, optedOut bool) error
}

type sqlStore struct{ db *sql.DB }

// NewSQLStore returns a Store backed by the blazebot schema.
func NewSQLStore(db *sql.DB) Store { return sqlStore{db: db} }

func (s sqlStore) Claim(ctx context.Context, guildID, userID string, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO blazebot.promo_state AS p (guild_id, user_id, last_post_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (guild_id, user_id) DO UPDATE SET last_post_at = EXCLUDED.last_post_at
		WHERE NOT p.opted_out AND (p.last_post_at IS NULL OR p.last_post_at <= $4)`,
		guildID, userID, at, at.Add(-cooldown))
	if err != nil {
		return false, fmt.Errorf("claim promo: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s sqlStore) Release(ctx context.Context, guildID, userID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE blazebot.promo_state SET last_post_at = NULL
		WHERE guild_id = $1 AND user_id = $2 AND last_post_at = $3`, guildID, userID, at)
	if err != nil {
		return fmt.Errorf("release promo claim: %w", err)
	}
	return nil
}

func (s sqlStore) SetOptOut(ctx context.Context, guildID, userID string, optedOut bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO blazebot.promo_state (guild_id, user_id, opted_out) VALUES ($1, $2, $3)
		ON CONFLICT (guild_id, user_id) DO UPDATE SET opted_out = EXCLUDED.opted_out`,
		guildID, userID, optedOut)
	if err != nil {
		return fmt.Errorf("set promo preference: %w", err)
	}
	return nil
}
