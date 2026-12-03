-- Migration: 000055_destination_retention_options
-- More of restic's retention options per destination, and a prune that can
-- run on its own schedule instead of with every forget.
--
-- retention_within and retention_within_{hourly,daily,weekly,monthly,yearly}
-- are restic durations such as '30d' or '1y6m' (--keep-within*), '' for no
-- such rule. retention_keep_tags is a JSON array of tags whose snapshots are
-- always kept (--keep-tag, once per tag).
--
-- prune_schedule is a cron expression. '' prunes with every retention sweep
-- (forget --prune), as before; otherwise the sweep only forgets and a prune
-- job on this schedule frees the space. prune_max_unused is restic's
-- --max-unused, '' for restic's default. last_prune_* is the outcome of the
-- most recent prune job; no FK on the job id, as for last_check_job_id.
--
-- Every default keeps an existing destination's retention exactly as it was.
ALTER TABLE destinations ADD COLUMN retention_within TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_within_hourly TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_within_daily TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_within_weekly TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_within_monthly TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_within_yearly TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN retention_keep_tags TEXT NOT NULL DEFAULT '[]';
ALTER TABLE destinations ADD COLUMN prune_schedule TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN prune_max_unused TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN last_prune_at TIMESTAMP;
ALTER TABLE destinations ADD COLUMN last_prune_status TEXT NOT NULL DEFAULT '';
ALTER TABLE destinations ADD COLUMN last_prune_job_id TEXT;

-- Whether the agent reported AgentCapabilities.retention_options at its last
-- registration: it applies these options. An older agent would ignore them
-- and forget more than the destination asks to keep.
ALTER TABLE agents ADD COLUMN retention_options_available BOOLEAN NOT NULL DEFAULT false;
