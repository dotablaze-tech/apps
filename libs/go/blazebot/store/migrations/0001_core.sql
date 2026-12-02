CREATE SCHEMA IF NOT EXISTS blazebot;

CREATE TABLE IF NOT EXISTS blazebot.schema_migrations (
    version    text PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS blazebot.guilds (
    id        text PRIMARY KEY,
    joined_at timestamptz NOT NULL DEFAULT now()
);
