-- Migration: 000057_snapshot_disappearance_alert
-- Alerts when snapshots disappear from a repository, or its size drops
-- sharply, without Arkeep having removed them (see internal/vanished).
--
-- snapshots_listed_at is the time of the last repository listing the snapshot
-- records were reconciled against. Removals are judged against the Arkeep
-- retention sweeps and repairs run since then. NULL until the first listing
-- after this migration, which only sets the baseline: an upgrade does not
-- report records that went stale before it.
--
-- external_removal_at is when an unexplained removal or size drop was
-- detected, NULL when there is none or an admin acknowledged it. While it is
-- set the retention sweeps of the destination are held, so that a normal sweep
-- cannot make the deletions of an attacker worse.
--
-- external_prune_expected turns the alert off for a repository that is pruned
-- outside Arkeep on purpose, such as an append-only rest-server pruned by its
-- owner.
ALTER TABLE destinations ADD COLUMN snapshots_listed_at TIMESTAMP;
ALTER TABLE destinations ADD COLUMN external_removal_at TIMESTAMP;
ALTER TABLE destinations ADD COLUMN external_prune_expected BOOLEAN NOT NULL DEFAULT false;
