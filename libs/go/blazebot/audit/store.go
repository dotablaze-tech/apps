package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// Attachment is what is kept of a file posted with a message.
type Attachment struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

// Message is a cached copy of a message, so that edits and deletions can show
// what it said.
type Message struct {
	ID          string
	GuildID     string
	ChannelID   string
	AuthorID    string
	Content     string
	Attachments []Attachment
	CreatedAt   time.Time
	EditedAt    *time.Time
}

// Store keeps recent messages.
type Store interface {
	// Save inserts the message or replaces what is cached for its ID, unless
	// the cached copy has a newer edit. An unedited message is the oldest.
	Save(ctx context.Context, m Message) error
	// Get reports ok=false when the message is not cached.
	Get(ctx context.Context, id string) (m Message, ok bool, err error)
	Delete(ctx context.Context, ids ...string) error
	// Purge deletes messages created before the cutoff, in guildID or, when it
	// is empty, in every guild, and returns how many.
	Purge(ctx context.Context, guildID string, before time.Time) (int64, error)
}

type sqlStore struct{ db *sql.DB }

func (s sqlStore) Save(ctx context.Context, m Message) error {
	attachments := m.Attachments
	if attachments == nil {
		attachments = []Attachment{}
	}
	raw, err := json.Marshal(attachments)
	if err != nil {
		return fmt.Errorf("encode attachments: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO message_cache
			(message_id, guild_id, channel_id, author_id, content, attachments, created_at, edited_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (message_id) DO UPDATE
		SET content = EXCLUDED.content, attachments = EXCLUDED.attachments, edited_at = EXCLUDED.edited_at
		WHERE message_cache.edited_at IS NULL OR EXCLUDED.edited_at >= message_cache.edited_at`,
		m.ID, m.GuildID, m.ChannelID, m.AuthorID, m.Content, string(raw), m.CreatedAt, m.EditedAt)
	return err
}

func (s sqlStore) Get(ctx context.Context, id string) (Message, bool, error) {
	m := Message{ID: id}
	var raw []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT guild_id, channel_id, author_id, content, attachments, created_at, edited_at
		FROM message_cache WHERE message_id = $1`, id).
		Scan(&m.GuildID, &m.ChannelID, &m.AuthorID, &m.Content, &raw, &m.CreatedAt, &m.EditedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, err
	}
	if err := json.Unmarshal(raw, &m.Attachments); err != nil {
		return Message{}, false, fmt.Errorf("decode attachments: %w", err)
	}
	if len(m.Attachments) == 0 {
		m.Attachments = nil
	}
	return m, true, nil
}

func (s sqlStore) Delete(ctx context.Context, ids ...string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM message_cache WHERE message_id = ANY($1)", pq.Array(ids))
	return err
}

func (s sqlStore) Purge(ctx context.Context, guildID string, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		"DELETE FROM message_cache WHERE created_at < $1 AND ($2 = '' OR guild_id = $2)", before, guildID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
