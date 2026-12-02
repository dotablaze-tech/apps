-- One row per (guild, Twitch broadcaster). Keyed on the stable broadcaster id
-- so a renamed account keeps its state; login is only the last-seen name.
-- stream_id is the last stream an alert was posted for, so a restart
-- mid-stream does not post it again.
CREATE TABLE IF NOT EXISTS blazebot.stream_state (
    guild_id       text        NOT NULL,
    broadcaster_id text        NOT NULL,
    twitch_login   text        NOT NULL,
    live           boolean     NOT NULL DEFAULT false,
    stream_id      text,
    channel_id     text,
    message_id     text,
    started_at     timestamptz,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (guild_id, broadcaster_id)
);
