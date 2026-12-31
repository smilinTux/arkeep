-- Automatic restore tests (ADR 0033, issue #503): on its own schedule, a policy
-- has a sample of its latest snapshots restored from each of its destinations.
--
-- The defaults leave the tests of every existing policy off.
ALTER TABLE policies ADD COLUMN restore_test_mode TEXT NOT NULL DEFAULT 'off';
ALTER TABLE policies ADD COLUMN restore_test_schedule TEXT NOT NULL DEFAULT '';
-- The size limit of the sample restored from each snapshot, 1 GiB by default.
ALTER TABLE policies ADD COLUMN restore_test_max_bytes BIGINT NOT NULL DEFAULT 1073741824;
ALTER TABLE policies ADD COLUMN restore_test_healthcheck_url TEXT NOT NULL DEFAULT '';

-- The last test of the policy on each destination. The status is one of
-- passed, skipped_size, skipped_disk and failed, '' before the first test. No
-- foreign key on the job id, as for destinations.last_check_job_id.
ALTER TABLE policy_destinations ADD COLUMN last_restore_test_at TIMESTAMP;
ALTER TABLE policy_destinations ADD COLUMN last_restore_test_status TEXT NOT NULL DEFAULT '';
ALTER TABLE policy_destinations ADD COLUMN last_restore_test_job_id TEXT;
ALTER TABLE policy_destinations ADD COLUMN last_restore_test_passed_at TIMESTAMP;

-- What the test of a job restored, for restore test jobs only.
ALTER TABLE job_destinations ADD COLUMN restore_test_status TEXT NOT NULL DEFAULT '';
ALTER TABLE job_destinations ADD COLUMN restore_test_files BIGINT NOT NULL DEFAULT 0;
ALTER TABLE job_destinations ADD COLUMN restore_test_bytes BIGINT NOT NULL DEFAULT 0;

-- Whether the agent reported AgentCapabilities.restore_test at its last
-- registration.
ALTER TABLE agents ADD COLUMN restore_test_available BOOLEAN NOT NULL DEFAULT FALSE;
