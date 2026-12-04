-- Migration: 000061_server_self_backup
-- Built-in server self-backup and recovery kit (ADR 0033).
--
-- Whether the agent reported AgentCapabilities.server_backup at its last
-- registration: it runs JOB_TYPE_SERVER_BACKUP jobs. The self-backup
-- settings and the recovery kit record live in the settings table.
ALTER TABLE agents ADD COLUMN server_backup_available BOOLEAN NOT NULL DEFAULT false;

-- Server self-backup snapshots are the server's own encrypted archive, not a
-- restore point of any policy: they are never listed, browsed, downloaded or
-- restored through the snapshot pages. Records an earlier build made for them
-- (from the job report or a snapshot sync) are dropped; the snapshots stay in
-- the repository and the recovery kit is the way to them.
DELETE FROM snapshots
WHERE job_id IN (SELECT id FROM jobs WHERE type = 'server_backup')
   OR tags LIKE '%"arkeep-server"%';
