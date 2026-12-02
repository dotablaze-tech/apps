CREATE SCHEMA IF NOT EXISTS blazebot;

-- checksum is the sha256 of the file as applied; boot fails if a shipped
-- file is edited, because environments would otherwise silently diverge.
CREATE TABLE IF NOT EXISTS blazebot.schema_migrations (
    version    text PRIMARY KEY,
    checksum   text        NOT NULL,
    applied_at timestamptz NOT NULL DEFAULT now()
);
