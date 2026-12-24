-- When a member's own stream was last posted, so nobody is posted more often
-- than the cooldown allows, and whether they opted out.
CREATE TABLE IF NOT EXISTS blazebot.promo_state (
    guild_id     text        NOT NULL,
    user_id      text        NOT NULL,
    last_post_at timestamptz,
    opted_out    boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (guild_id, user_id)
);
