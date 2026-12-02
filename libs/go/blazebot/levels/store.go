package levels

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Member is one member's XP in a guild.
type Member struct {
	UserID   string
	XP       int64
	Messages int64
}

// Store holds member XP.
type Store interface {
	// Award counts one message and, if the member's last award is at least
	// cooldown old, adds xp. It returns the new total when it awarded. It is
	// safe against concurrent messages from one member.
	Award(ctx context.Context, guildID, userID string, xp int64, now time.Time, cooldown time.Duration) (total int64, awarded bool, err error)
	// Members returns everyone in the guild, highest XP first.
	Members(ctx context.Context, guildID string) ([]Member, error)
}

// SQLStore is the Store backed by the blazebot schema.
type SQLStore struct{ db *sql.DB }

// NewSQLStore returns a SQLStore using db, whose search_path must be the
// blazebot schema.
func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

// Award implements Store.
func (s *SQLStore) Award(ctx context.Context, guildID, userID string, xp int64, now time.Time, cooldown time.Duration) (int64, bool, error) {
	// The cooldown is part of the upsert: a second message waits for the row
	// lock and then sees the first one's last_award_at.
	var total int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO member_xp AS m (guild_id, user_id, xp, message_count, last_award_at, updated_at)
		VALUES ($1, $2, $3, 1, $4, $4)
		ON CONFLICT (guild_id, user_id) DO UPDATE
		SET xp = m.xp + excluded.xp, message_count = m.message_count + 1,
		    last_award_at = excluded.last_award_at, updated_at = excluded.updated_at
		WHERE m.last_award_at IS NULL OR m.last_award_at <= $5
		RETURNING xp`,
		guildID, userID, xp, now, now.Add(-cooldown)).Scan(&total)
	switch {
	case err == nil:
		return total, true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return 0, false, fmt.Errorf("award xp: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE member_xp SET message_count = message_count + 1, updated_at = $3 WHERE guild_id = $1 AND user_id = $2`,
		guildID, userID, now)
	if err != nil {
		return 0, false, fmt.Errorf("count message: %w", err)
	}
	return 0, false, nil
}

// Members implements Store.
func (s *SQLStore) Members(ctx context.Context, guildID string) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT user_id, xp, message_count FROM member_xp WHERE guild_id = $1 ORDER BY xp DESC, user_id`, guildID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.XP, &m.Messages); err != nil {
			return nil, fmt.Errorf("list members: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	return out, nil
}
