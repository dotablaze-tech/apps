-- Records who was welcomed and when auto-roles were granted, so a repeated
-- GUILD_MEMBER_ADD or a late pending=false update never double-posts.
CREATE TABLE IF NOT EXISTS blazebot.welcomes (
    guild_id         text        NOT NULL,
    user_id          text        NOT NULL,
    welcomed_at      timestamptz,
    roles_granted_at timestamptz,
    PRIMARY KEY (guild_id, user_id)
);
