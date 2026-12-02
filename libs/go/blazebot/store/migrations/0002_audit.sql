-- Discord sends no content with MESSAGE_DELETE and only the new content with
-- MESSAGE_UPDATE, so audit logging keeps its own copy of recent messages.
-- Rows older than the retention window (7 days) are purged by the bot.
CREATE TABLE IF NOT EXISTS blazebot.message_cache (
    message_id  text PRIMARY KEY,
    guild_id    text        NOT NULL,
    channel_id  text        NOT NULL,
    author_id   text        NOT NULL,
    content     text        NOT NULL DEFAULT '',
    attachments jsonb       NOT NULL DEFAULT '[]'::jsonb,
    created_at  timestamptz NOT NULL,
    edited_at   timestamptz
);

CREATE INDEX IF NOT EXISTS message_cache_created_at_idx ON blazebot.message_cache (created_at);
CREATE INDEX IF NOT EXISTS message_cache_channel_idx ON blazebot.message_cache (guild_id, channel_id);
