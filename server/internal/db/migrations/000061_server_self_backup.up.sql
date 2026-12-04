-- Migration: 000061_server_self_backup
-- Built-in server self-backup and recovery kit (ADR 0033).
--
-- Whether the agent reported AgentCapabilities.server_backup at its last
-- registration: it runs JOB_TYPE_SERVER_BACKUP jobs. The self-backup
-- settings and the recovery kit record live in the settings table.
ALTER TABLE agents ADD COLUMN server_backup_available BOOLEAN NOT NULL DEFAULT false;
