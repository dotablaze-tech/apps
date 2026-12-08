package twitch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// record is what is known about one broadcaster in one guild. StreamID is the
// last stream an alert was posted for.
type record struct {
	BroadcasterID string
	// Login is the name last seen for the account.
	Login     string
	Live      bool
	StreamID  string
	ChannelID string
	MessageID string
	StartedAt time.Time
	// LastSeen is when the broadcaster was last seen live. It is kept in the
	// updated_at column, which every save sets.
	LastSeen time.Time
}

type stateStore interface {
	// Get returns the zero record when nothing is stored.
	Get(ctx context.Context, guildID, broadcasterID string) (record, error)
	Save(ctx context.Context, guildID string, r record) error
}

type sqlStore struct{ db *sql.DB }

func (s sqlStore) Get(ctx context.Context, guildID, broadcasterID string) (record, error) {
	r := record{BroadcasterID: broadcasterID}
	var startedAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT twitch_login, live, COALESCE(stream_id, ''), COALESCE(channel_id, ''), COALESCE(message_id, ''), started_at, updated_at
		FROM stream_state WHERE guild_id = $1 AND broadcaster_id = $2`, guildID, broadcasterID).
		Scan(&r.Login, &r.Live, &r.StreamID, &r.ChannelID, &r.MessageID, &startedAt, &r.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, nil
	}
	if err != nil {
		return record{}, fmt.Errorf("read stream state: %w", err)
	}
	r.StartedAt = startedAt.Time
	return r, nil
}

func (s sqlStore) Save(ctx context.Context, guildID string, r record) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO stream_state
			(guild_id, broadcaster_id, twitch_login, live, stream_id, channel_id, message_id, started_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, COALESCE($9, now()))
		ON CONFLICT (guild_id, broadcaster_id) DO UPDATE SET
			twitch_login = EXCLUDED.twitch_login, live = EXCLUDED.live, stream_id = EXCLUDED.stream_id,
			channel_id = EXCLUDED.channel_id, message_id = EXCLUDED.message_id,
			started_at = EXCLUDED.started_at, updated_at = EXCLUDED.updated_at`,
		guildID, r.BroadcasterID, r.Login, r.Live, r.StreamID, r.ChannelID, r.MessageID,
		sql.NullTime{Time: r.StartedAt, Valid: !r.StartedAt.IsZero()},
		sql.NullTime{Time: r.LastSeen, Valid: !r.LastSeen.IsZero()})
	if err != nil {
		return fmt.Errorf("save stream state: %w", err)
	}
	return nil
}
