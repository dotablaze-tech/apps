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
	UserID string
	// Username is the name the member had when imported, filled by Page.
	Username string
	XP       int64
	Messages int64
}

// Store holds member XP.
type Store interface {
	// Award adds xp and counts the message if the member's last award is at
	// least cooldown old, and returns the new total when it awarded. Only
	// awarded messages are counted, as MEE6 counts them, so an import compares
	// like with like. It is safe against concurrent messages from one member.
	Award(ctx context.Context, guildID, userID string, xp int64, now time.Time, cooldown time.Duration) (total int64, awarded bool, err error)
	// Members returns everyone in the guild, highest XP first.
	Members(ctx context.Context, guildID string) ([]Member, error)
	// AwardedSince returns members whose most recent award is at or after since.
	AwardedSince(ctx context.Context, guildID string, since time.Time) ([]Member, error)
	// XP returns a member's total, zero when they have no XP record.
	XP(ctx context.Context, guildID, userID string) (int64, error)
	// Page returns members in that order from offset, with the total number.
	Page(ctx context.Context, guildID string, offset, limit int) (members []Member, total int, err error)
	// Rank returns a member and their 1-based place in that order; found is
	// false when they have no XP record.
	Rank(ctx context.Context, guildID, userID string) (m Member, position int, found bool, err error)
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

// AwardedSince implements Store.
func (s *SQLStore) AwardedSince(ctx context.Context, guildID string, since time.Time) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT user_id, xp, message_count FROM member_xp WHERE guild_id = $1 AND last_award_at >= $2 ORDER BY xp DESC, user_id`, guildID, since)
	if err != nil {
		return nil, fmt.Errorf("list recently active members: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.XP, &m.Messages); err != nil {
			return nil, fmt.Errorf("list recently active members: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list recently active members: %w", err)
	}
	return out, nil
}

// XP implements Store.
func (s *SQLStore) XP(ctx context.Context, guildID, userID string) (int64, error) {
	var xp int64
	err := s.db.QueryRowContext(ctx,
		`SELECT xp FROM member_xp WHERE guild_id = $1 AND user_id = $2`, guildID, userID).Scan(&xp)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read xp: %w", err)
	}
	return xp, nil
}

// Page implements Store.
func (s *SQLStore) Page(ctx context.Context, guildID string, offset, limit int) ([]Member, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM member_xp WHERE guild_id = $1`, guildID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count members: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.user_id, COALESCE(i.username, ''), m.xp, m.message_count
		FROM member_xp m LEFT JOIN mee6_import i USING (guild_id, user_id)
		WHERE m.guild_id = $1 ORDER BY m.xp DESC, m.user_id LIMIT $2 OFFSET $3`, guildID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("page members: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Member
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Username, &m.XP, &m.Messages); err != nil {
			return nil, 0, fmt.Errorf("page members: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("page members: %w", err)
	}
	return out, total, nil
}

// Rank implements Store.
func (s *SQLStore) Rank(ctx context.Context, guildID, userID string) (Member, int, bool, error) {
	m := Member{UserID: userID}
	var position int
	err := s.db.QueryRowContext(ctx, `
		SELECT m.xp, m.message_count, 1 + (
			SELECT count(*) FROM member_xp o
			WHERE o.guild_id = m.guild_id AND (o.xp > m.xp OR (o.xp = m.xp AND o.user_id < m.user_id)))
		FROM member_xp m WHERE m.guild_id = $1 AND m.user_id = $2`, guildID, userID).Scan(&m.XP, &m.Messages, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, 0, false, nil
	}
	if err != nil {
		return Member{}, 0, false, fmt.Errorf("rank member: %w", err)
	}
	return m, position, true, nil
}

// Import implements ImportStore. It leaves last_award_at alone, so importing
// never grants an early award.
func (s *SQLStore) Import(ctx context.Context, guildID string, players []Player, at time.Time, allowDecrease bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	// A no-op once the transaction has committed.
	defer func() { _ = tx.Rollback() }()
	for _, p := range players {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO mee6_import (guild_id, user_id, username, xp, level, message_count, imported_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (guild_id, user_id) DO UPDATE
			SET username = excluded.username, xp = excluded.xp, level = excluded.level,
			    message_count = excluded.message_count, imported_at = excluded.imported_at`,
			guildID, p.ID, p.Username, p.XP, p.Level, p.Messages, at)
		if err != nil {
			return fmt.Errorf("import snapshot of %s: %w", p.ID, err)
		}
		// The guard is part of the upsert because the bot may award XP between
		// the caller's comparison and this write.
		res, err := tx.ExecContext(ctx, `
			INSERT INTO member_xp AS m (guild_id, user_id, xp, message_count, updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (guild_id, user_id) DO UPDATE
			SET xp = excluded.xp, message_count = excluded.message_count, updated_at = excluded.updated_at
			WHERE (m.xp, m.message_count) IS DISTINCT FROM (excluded.xp, excluded.message_count)
			  AND ($6 OR (excluded.xp >= m.xp AND excluded.message_count >= m.message_count))`,
			guildID, p.ID, p.XP, p.Messages, at, allowDecrease)
		if err != nil {
			return fmt.Errorf("import xp of %s: %w", p.ID, err)
		}
		written, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("import xp of %s: %w", p.ID, err)
		}
		if written > 0 || allowDecrease {
			continue
		}
		// Either unchanged or refused. The upsert locks the row even when it
		// skips it, so this reads what the guard judged.
		var lower bool
		err = tx.QueryRowContext(ctx,
			`SELECT xp > $3 OR message_count > $4 FROM member_xp WHERE guild_id = $1 AND user_id = $2`,
			guildID, p.ID, p.XP, p.Messages).Scan(&lower)
		if err != nil {
			return fmt.Errorf("import xp of %s: %w", p.ID, err)
		}
		if lower {
			return fmt.Errorf("import xp of %s, nothing written: %w", p.ID, ErrWouldDecrease)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	return nil
}
