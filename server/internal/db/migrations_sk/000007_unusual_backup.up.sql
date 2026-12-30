-- Migration: 000007_unusual_backup
-- Marks a snapshot that looks very different from the usual ones of its
-- policy: most files gone, or almost everything rewritten (see
-- internal/unusual).
--
-- unusual is what was found, as JSON, and '' for an ordinary snapshot.
-- unusual_accepted_at is when an admin reviewed it, NULL until then. While a
-- policy has an unusual snapshot nobody reviewed, retention keeps all of its
-- snapshots on that destination: the good ones before it must not age out.
ALTER TABLE snapshots ADD COLUMN unusual TEXT NOT NULL DEFAULT '';
ALTER TABLE snapshots ADD COLUMN unusual_accepted_at TIMESTAMP;
