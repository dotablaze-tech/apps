-- Total XP per member; the level is derived from it with MEE6's curve
-- (5L^2 + 50L + 100 XP from level L to L+1), so only XP is stored.
CREATE TABLE IF NOT EXISTS blazebot.member_xp (
    guild_id      text        NOT NULL,
    user_id       text        NOT NULL,
    xp            bigint      NOT NULL DEFAULT 0 CHECK (xp >= 0),
    message_count bigint      NOT NULL DEFAULT 0 CHECK (message_count >= 0),
    last_award_at timestamptz,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (guild_id, user_id)
);

-- user_id breaks ties so equal-XP ranks are stable between queries.
CREATE INDEX IF NOT EXISTS member_xp_rank_idx ON blazebot.member_xp (guild_id, xp DESC, user_id);

-- The MEE6 leaderboard as last imported, kept so the import can be diffed
-- against MEE6 and re-run idempotently.
CREATE TABLE IF NOT EXISTS blazebot.mee6_import (
    guild_id      text        NOT NULL,
    user_id       text        NOT NULL,
    username      text        NOT NULL DEFAULT '',
    xp            bigint      NOT NULL CHECK (xp >= 0),
    level         integer     NOT NULL CHECK (level >= 0),
    message_count bigint      NOT NULL DEFAULT 0 CHECK (message_count >= 0),
    imported_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (guild_id, user_id)
);
