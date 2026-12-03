-- Migration: 000060_destination_size_samples
-- The history of each destination's repository size, so the GUI can chart how
-- a repository grows and project where it is heading. A sample is the restic
-- raw-data size the agent reports after a backup, an import or a snapshot
-- sync, the value destinations.repo_size_bytes already caches. Samples less
-- than an hour apart are merged into the newest one, so a destination keeps at
-- most one sample per hour however often it is backed up.
--
-- Each destination with a known size starts with that size as its first
-- sample. Its id is the destination's own id, which is unique here and needs
-- no UUID function, so the backfill is the same on SQLite and PostgreSQL.
CREATE TABLE IF NOT EXISTS destination_size_samples (
    id              TEXT        NOT NULL PRIMARY KEY,
    destination_id  TEXT        NOT NULL,
    size_bytes      BIGINT      NOT NULL DEFAULT 0,
    sampled_at      TIMESTAMP   NOT NULL,

    CONSTRAINT fk_destination_size_samples_destination FOREIGN KEY (destination_id) REFERENCES destinations (id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_destination_size_samples_destination_sampled
    ON destination_size_samples (destination_id, sampled_at);

INSERT INTO destination_size_samples (id, destination_id, size_bytes, sampled_at)
    SELECT id, id, repo_size_bytes, repo_size_updated_at
    FROM destinations
    WHERE repo_size_updated_at IS NOT NULL AND deleted_at IS NULL;
