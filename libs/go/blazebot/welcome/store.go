package welcome

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Record is what is stored about one member. A zero time means never.
type Record struct {
	WelcomedAt     time.Time
	RolesGrantedAt time.Time
}

// Store keeps member records across restarts.
type Store interface {
	// Get returns the member's record; found is false when there is none.
	Get(ctx context.Context, guildID, userID string) (r Record, found bool, err error)
	// ClaimWelcome sets welcomed_at to at, unless the member was already
	// welcomed at or after since. It is atomic, so only one of several
	// concurrent callers is told to post.
	ClaimWelcome(ctx context.Context, guildID, userID string, since, at time.Time) (claimed bool, err error)
	// ReleaseWelcome clears welcomed_at after a post that did not happen.
	ReleaseWelcome(ctx context.Context, guildID, userID string) error
	MarkRolesGranted(ctx context.Context, guildID, userID string, at time.Time) error
	Delete(ctx context.Context, guildID, userID string) error
}

type sqlStore struct{ db *sql.DB }

// NewSQLStore stores records in the welcomes table of db.
func NewSQLStore(db *sql.DB) Store { return sqlStore{db} }

func (s sqlStore) Get(ctx context.Context, guildID, userID string) (Record, bool, error) {
	var welcomed, granted sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT welcomed_at, roles_granted_at FROM blazebot.welcomes WHERE guild_id = $1 AND user_id = $2`,
		guildID, userID).Scan(&welcomed, &granted)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	return Record{WelcomedAt: welcomed.Time, RolesGrantedAt: granted.Time}, true, nil
}

func (s sqlStore) ClaimWelcome(ctx context.Context, guildID, userID string, since, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO blazebot.welcomes AS w (guild_id, user_id, welcomed_at) VALUES ($1, $2, $3)
		 ON CONFLICT (guild_id, user_id) DO UPDATE SET welcomed_at = EXCLUDED.welcomed_at
		 WHERE w.welcomed_at IS NULL OR w.welcomed_at < $4`,
		guildID, userID, at, since)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s sqlStore) ReleaseWelcome(ctx context.Context, guildID, userID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE blazebot.welcomes SET welcomed_at = NULL WHERE guild_id = $1 AND user_id = $2`,
		guildID, userID)
	return err
}

func (s sqlStore) MarkRolesGranted(ctx context.Context, guildID, userID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO blazebot.welcomes (guild_id, user_id, roles_granted_at) VALUES ($1, $2, $3)
		 ON CONFLICT (guild_id, user_id) DO UPDATE SET roles_granted_at = EXCLUDED.roles_granted_at`,
		guildID, userID, at)
	return err
}

func (s sqlStore) Delete(ctx context.Context, guildID, userID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM blazebot.welcomes WHERE guild_id = $1 AND user_id = $2`, guildID, userID)
	return err
}
