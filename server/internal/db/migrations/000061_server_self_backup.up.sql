-- Migration: 000061_server_self_backup
-- Built-in server self-backup and recovery kit (ADR 0033).
--
-- Whether the agent reported AgentCapabilities.server_backup at its last
-- registration: it runs JOB_TYPE_SERVER_BACKUP jobs. The self-backup
-- settings and the recovery kit record live in the settings table.
ALTER TABLE agents ADD COLUMN server_backup_available BOOLEAN NOT NULL DEFAULT false;

-- When two-factor authentication was last turned off for the account, by the
-- user or by an administrator. A recovery kit export is refused for a while
-- afterwards, so a stolen password cannot first remove the second factor and
-- then export the kit at once.
ALTER TABLE users ADD COLUMN two_factor_disabled_at TIMESTAMP NULL;

-- Server self-backup snapshots are the server's own encrypted archive, not a
-- restore point of any policy: they are never listed, browsed, downloaded or
-- restored through the snapshot pages. Records an earlier build of this
-- feature made for them from the job report are dropped. Only rows created by
-- a self-backup job are touched: the job type is matched exactly, and no tag
-- is matched, so a user's own snapshot carrying a similar tag stays.
DELETE FROM snapshots
WHERE job_id IN (SELECT id FROM jobs WHERE type = 'server_backup');
