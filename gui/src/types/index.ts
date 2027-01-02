// types/index.ts — Shared TypeScript interfaces for the Arkeep GUI.
//
// These types mirror the JSON shapes returned by the REST API (server/internal/api/).
// Keep them in sync with the Go structs in server/internal/db/models.go and the
// API response helpers in server/internal/api/response.go.
//
// Naming convention:
//   - Types that map directly to database models use the model name (Agent, Policy, …)
//   - Request/response envelopes use the suffix Request / Response
//   - Enum-like string unions are defined as const objects + typeof for autocomplete

// ─── Enums ────────────────────────────────────────────────────────────────────

export const UserRole = {
  Admin: 'admin',
  User: 'user',
} as const
export type UserRole = (typeof UserRole)[keyof typeof UserRole]

export const AgentStatus = {
  Online: 'online',
  Offline: 'offline',
  Unknown: 'unknown',
} as const
export type AgentStatus = (typeof AgentStatus)[keyof typeof AgentStatus]

export const JobStatus = {
  Pending: 'pending',
  // Waiting: queued because a destination is busy with another backup or
  // retention sweep; starts on its own once all its destinations are free.
  Waiting: 'waiting',
  Running: 'running',
  Succeeded: 'succeeded',
  Failed: 'failed',
  Cancelled: 'cancelled',
  // Interrupted: the agent vanished mid-run (host shut down, sleep, network
  // loss) rather than the backup failing. Eligible for automatic resume.
  Interrupted: 'interrupted',
  // Skipped: a destination row left out of the run (e.g. removed from the
  // policy while the job was waiting). Only ever set on destination rows.
  Skipped: 'skipped',
} as const
export type JobStatus = (typeof JobStatus)[keyof typeof JobStatus]
export const JobType = {
  Backup: 'backup',
  Restore: 'restore',
  Retention: 'retention',
  Check: 'check',
  // Repair: one restic repair command run under the destination's
  // maintenance mode (ADR 0026).
  Repair: 'repair',
  // Prune: a destination's own restic prune, on the prune schedule of its
  // retention options (server prunescheduler).
  Prune: 'prune',
  // ServerBackup: the server's own database and data directory, written to
  // a destination's repository by its maintenance agent (ADR 0100).
  ServerBackup: 'server_backup',
  // RestoreTest: restores a sample of a policy's latest snapshots from one
  // destination and checks it (ADR 0033).
  RestoreTest: 'restore_test',
} as const
export type JobType = (typeof JobType)[keyof typeof JobType]

export const DestinationType = {
  Local: 'local',
  S3: 's3',
  SFTP: 'sftp',
  RestServer: 'rest',
  Rclone: 'rclone',
} as const
export type DestinationType = (typeof DestinationType)[keyof typeof DestinationType]

// ─── Core models ──────────────────────────────────────────────────────────────

export interface User {
  id: string
  email: string
  display_name: string
  role: UserRole
  is_active: boolean
  is_oidc: boolean      // true for OIDC-provisioned accounts
  two_factor_enabled: boolean
  last_login_at: string | null
  created_at: string
  must_change_password: boolean // set by an admin's Set password
}

// ─── Two-factor authentication ────────────────────────────────────────────────

export interface TwoFactorStatus {
  enabled: boolean
  pending: boolean // a secret was generated via setup but never confirmed
  recovery_codes_remaining: number
}

export interface TwoFactorSetupResponse {
  secret: string
  otpauth_url: string
}

export interface TwoFactorRecoveryCodesResponse {
  recovery_codes: string[]
}

/**
 * What an API token may do (ADR 0030): read makes GET requests with the user
 * role's rights; operate also runs policies, retention sweeps, checks and
 * snapshot syncs and cancels jobs; write also changes the configuration. Only
 * admins hold operate and write.
 */
export type ApiTokenScope = 'read' | 'operate' | 'write'

/** An API token (ADR 0027). The token itself is only returned once, by its creation. */
export interface ApiToken {
  id: string
  name: string
  hint: string // the first characters of the token, e.g. "ark_Ab3x"
  scope: ApiTokenScope
  expires_at: string | null
  last_used_at: string | null
  created_at: string
  // Set in the admin listing only.
  user_id?: string
  user_email?: string
}

export interface CreatedApiToken extends ApiToken {
  token: string
}

export interface Agent {
  id: string
  name: string
  hostname: string
  os: string
  arch: string
  status: AgentStatus
  version: string
  // Versions of the restic and rclone binaries embedded in the agent;
  // empty for agents that do not report them.
  restic_version: string
  rclone_version: string
  docker_available: boolean
  // restore_test_available: older agents cannot run the automatic restore tests.
  restore_test_available: boolean
  // identity_bound is true once the agent registered with its mTLS client
  // certificate; RPCs from any other certificate are refused.
  identity_bound: boolean
  last_seen_at: string | null
  created_at: string
  updated_at: string
  // deleted_at is omitted — soft-deleted agents are not returned by the API
}

// VolumeInfo is returned by GET /api/v1/agents/{id}/volumes.
// Mirrors the Docker volume metadata exposed by the agent's docker package.
export interface VolumeInfo {
  name: string
  mountpoint: string
  driver: string
}

// ─── Destination ──────────────────────────────────────────────────────────────

export interface Destination {
  id: string
  name: string
  type: DestinationType
  config: string
  // repository_password is always masked ("***") on read
  repository_password: string
  enabled: boolean
  created_at: string
  updated_at: string
  // repo_size_bytes is the real deduplicated on-disk size of this destination's
  // restic repository, refreshed after each backup/import. 0 until first measured.
  repo_size_bytes: number
  repo_size_updated_at: string // RFC3339, empty until first measured
  // repo_initialized_at: when the repository was first known to exist (RFC3339),
  // empty until then. Once set, backups no longer create the repository: a
  // missing one fails them until an admin resets it.
  repo_initialized_at: string
  // has_repo_password: true when this destination has a repository password
  // on file, captured when it was imported from a pre-existing repository.
  // Never the password itself — credentials are write-only.
  has_repo_password: boolean
  // has_maintenance_credentials: true when this destination has a separate
  // maintenance credential set (ADR 0031): only its maintenance agent then
  // receives credentials meant to delete. Never the credentials themselves.
  has_maintenance_credentials: boolean

  // Retention (issue #130) — one configuration per destination, applied
  // uniformly to every policy's own snapshot-tag pool here.
  retention_last: number
  retention_hourly: number
  retention_daily: number
  retention_weekly: number
  retention_monthly: number
  retention_yearly: number
  retention_schedule: string // cron expression; '' = unconfigured
  retention_enabled: boolean
  retention_agent_id: string // '' = unset
  retention_agent_name: string
  // append_only: repositories that can never support restic forget --prune
  // (e.g. WORM/object-lock storage) — retention is never scheduled for these.
  append_only: boolean
  // retention_needs_review: set by the migration backfill when this
  // destination was shared by 2+ policies with no single retention
  // configuration to inherit unambiguously. Cleared once an admin explicitly
  // saves retention config for this destination.
  retention_needs_review: boolean
  // Retention scope (issue #559): 'policies' sweeps only the snapshots of
  // the attached policies; 'repository' also sweeps every other snapshot of
  // the repository (imported ones, those of detached policies) in one more
  // pass, grouped by retention_group_by and narrowed by retention_hosts and
  // retention_tags (empty for every snapshot). Changed through
  // PUT /destinations/{id}/retention-scope only.
  retention_scope: RetentionScope
  retention_group_by: RetentionGroupBy
  retention_hosts: string[]
  retention_tags: string[]
  // repository_retention_available: the maintenance agent runs the
  // repository-wide pass and its preview.
  repository_retention_available: boolean
  // More keep rules: restic durations such as '30d' or '1y6m' for
  // --keep-within and --keep-within-{hourly,daily,...}, '' for no such rule,
  // and tags whose snapshots are always kept (--keep-tag).
  retention_within: string
  retention_within_hourly: string
  retention_within_daily: string
  retention_within_weekly: string
  retention_within_monthly: string
  retention_within_yearly: string
  retention_keep_tags: string[]
  // prune_schedule: cron expression of the destination's own prune job; ''
  // prunes with every retention run, as before. prune_max_unused is restic's
  // --max-unused ('5%', '10G', 'unlimited'), '' for restic's default.
  prune_schedule: string
  prune_max_unused: string
  // Most recent completed prune job: last_prune_status is '' when none has
  // completed yet.
  last_prune_at: string // RFC3339, '' if never
  last_prune_status: '' | 'succeeded' | 'failed'
  last_prune_job_id: string
  // retention_options_available: the maintenance agent applies the options
  // above; an older one does not, and the server refuses them for it.
  retention_options_available: boolean

  // Integrity check (issue #307) — restic check on its own schedule, run by
  // retention_agent_id, the destination's maintenance agent.
  check_enabled: boolean
  check_schedule: string // cron expression; '' = unconfigured
  check_mode: CheckMode
  check_subset_percent: number // used by mode 'subset' only
  // Most recent completed check: last_check_status is '' when none has
  // completed yet, otherwise 'succeeded' or 'failed'.
  last_check_at: string // RFC3339, '' if never
  last_check_status: '' | 'succeeded' | 'failed'
  last_check_job_id: string
  // Staleness alerts of retention and the check (-1 automatic, 0 off, else
  // hours), the limits in effect (0 = not watched) and the current breaches
  // ('' if none). The Healthchecks.io ping URLs are '' for non-admins.
  retention_stale_after_hours: number
  retention_stale_limit_hours: number
  retention_stale_since: string
  check_stale_after_hours: number
  check_stale_limit_hours: number
  check_stale_since: string
  retention_healthcheck_url: string
  check_healthcheck_url: string
  // Mode 'rolling': the next run reads part check_rolling_next of
  // check_rolling_parts. last_full_coverage_at: when the pack data was last
  // read in full without error, by a full check or a completed rolling cycle.
  check_rolling_parts: number
  check_rolling_next: number
  last_full_coverage_at: string // RFC3339, '' if never
  // policy_count: how many live policies write to this destination — backs
  // the "already used by N other policies" notice in the policy editor's
  // destination picker.
  policy_count: number
  // locks: the jobs holding this destination's repository, oldest first,
  // empty when free (issue #319). Backups share it; a retention sweep or
  // integrity check holds it alone. Explains why a job here is waiting.
  locks: DestinationLock[]
  // maintenance: the destination's maintenance mode (ADR 0026), null when it
  // is not in maintenance. No job can claim it meanwhile: backups, retention
  // sweeps and checks wait and start once it ends.
  maintenance: DestinationMaintenance | null
  // repair_available: the maintenance agent reported that it can run repairs.
  repair_available: boolean
  // external_removal_at: when snapshots vanished from the repository, or it
  // shrank, without Arkeep removing anything; '' when there is no such alert
  // or an admin acknowledged it. Retention sweeps are held meanwhile.
  external_removal_at: string
  // external_prune_expected: the repository is pruned outside Arkeep on
  // purpose, so removals there raise no alert.
  external_prune_expected: boolean
  // probe_results: the latest "Test destination" of each credential role
  // ('backup', 'maintenance'), empty until the first one.
  probe_results: Record<string, DestinationProbeRecord>
}

export type RetentionScope = 'policies' | 'repository'
export type RetentionGroupBy = 'host,paths,tags' | 'host,paths'

// Body of PUT /destinations/{id}/retention-scope and, without scope and
// confirm, of POST /destinations/{id}/retention-scope/preview. confirm: the
// destination's name, required to switch to the repository scope.
export interface RetentionScopeRequest {
  scope?: RetentionScope
  group_by?: RetentionGroupBy
  hosts?: string[]
  tags?: string[]
  confirm?: string
}

// One snapshot the repository-wide pass would remove. policy_snapshot: an
// Arkeep policy made it (it carries a "policy:" tag).
export interface RetentionPreviewSnapshot {
  id: string
  time: string
  hostname: string
  paths: string[]
  tags: string[]
  policy_snapshot: boolean
}

// One group restic applies the keep rules to.
export interface RetentionPreviewGroup {
  host: string
  paths: string[]
  tags: string[]
  keep_count: number
  remove_count: number
  remove_policy_count: number
  remove: RetentionPreviewSnapshot[]
}

// What the repository-wide pass would do now. The counts are complete;
// truncated: the agent listed only part of the snapshots to remove.
export interface RetentionPreview {
  group_by: RetentionGroupBy
  hosts: string[]
  tags: string[]
  keep_count: number
  remove_count: number
  remove_policy_count: number
  truncated: boolean
  groups: RetentionPreviewGroup[]
}

// ─── Destination probe ────────────────────────────────────────────────────────

// What one check of a destination probe found: allowed, denied for lack of
// permission, failed for another reason, or not tried (skipped).
export type ProbeStatus = 'allowed' | 'denied' | 'failed' | 'skipped'

export interface ProbeCheck {
  status: ProbeStatus
  detail?: string // the backend's words when denied, failed or skipped
}

// ProbeResult mirrors shared/probe.Result.
export interface ProbeResult {
  backend: 'local' | 's3' | 'rest' | 'rclone' | string
  reachable: ProbeCheck
  list: ProbeCheck
  read: ProbeCheck
  write: ProbeCheck
  delete: ProbeCheck
  // version_delete: on a versioned bucket, whether the key could also remove
  // the stored versions of the probe object.
  version_delete?: ProbeCheck
  versioning?: 'enabled' | 'suspended' | 'unversioned' | 'unknown'
  retention_mode?: string // Object Lock default retention: GOVERNANCE or COMPLIANCE
  retain_until?: string // RFC3339
  left_behind?: string[] // probe objects the probe could not remove
  free_bytes?: number
  total_bytes?: number
}

export interface DestinationProbeRecord {
  agent_id: string
  agent_name: string
  probed_at: string // RFC3339
  result: ProbeResult
  // stale: the destination's type, config or the credentials of this role
  // changed after the probe ran.
  stale?: boolean
}

// POST /api/v1/destinations/{id}/probe
export interface ProbeDestinationRequest {
  agent_id: string
  role?: 'backup' | 'maintenance'
}

export interface ProbeDestinationResponse extends DestinationProbeRecord {
  role: string
}

export interface DestinationMaintenance {
  since: string // RFC3339
  by: string // email of the admin who started it
  // repair_job_id: set when a repair put the destination in maintenance for
  // its own duration; '' when an admin did.
  repair_job_id: string
  // effective: no job holds the destination any more, so a repair can start.
  effective: boolean
}

// One job's hold on a destination's repository.
export interface DestinationLock {
  job_id: string
  mode: 'shared' | 'exclusive'
  since: string // RFC3339
}

// structure: repository metadata only; subset: plus a share of the pack data;
// full: plus all pack data; rolling: plus the next of check_rolling_parts
// parts of the pack data, so every pack is read over that many runs.
export type CheckMode = 'structure' | 'subset' | 'full' | 'rolling'

// CheckParams are the settings a check job ran with (its params): part and
// parts are set for mode 'rolling' only.
export interface CheckParams {
  mode: CheckMode
  subset_percent?: number
  part?: number
  parts?: number
}

// ─── Policy ───────────────────────────────────────────────────────────────────

export type RestoreTestMode = 'off' | 'restore' | 'restore_verify'

// passed; skipped_size: some of the data fits no file in the size limit;
// skipped_disk: the agent had too little free space; failed.
export type RestoreTestStatus = 'passed' | 'skipped_size' | 'skipped_disk' | 'failed'

// RestoreTestParams are the settings a restore test job ran with (its params).
export interface RestoreTestParams {
  mode: RestoreTestMode
  max_bytes: number
}

// What a restore test restored and checked on a destination.
interface RestoreTestResult {
  status: RestoreTestStatus
  files: number
  bytes: number
}

// RestoreTestTriggerResponse: the job testing each enabled destination of the
// policy, or why it has none.
export interface RestoreTestTriggerResponse {
  jobs: { destination_id: string; destination_name: string; job_id: string }[]
  skipped: { destination_id: string; destination_name: string; reason: string }[]
}

export interface PolicyDestination {
  destination_id: string
  destination_name: string // denormalized for display; populated by server join
  priority: number // lower = higher priority; used for 3-2-1 ordering
  // The last restore test of the policy on this destination ('' = none yet)
  // and the last one that passed.
  last_restore_test_at: string | null
  last_restore_test_status: RestoreTestStatus | ''
  last_restore_test_job_id: string
  last_restore_test_passed_at: string | null
}

export type NotifyOverride = 'inherit' | 'always' | 'never'

export interface Policy {
  id: string
  name: string
  agent_id: string
  agent_name: string
  sources: string           // JSON string — parse client-side when needed
  schedule: string
  hook_pre_backup: string   // JSON string or empty
  hook_post_backup: string  // JSON string or empty
  exclude_patterns: string  // JSON array string or empty
  // restic --exclude-caches, --exclude-if-present (JSON array of
  // "filename[:header]") and --one-file-system.
  exclude_caches: boolean
  exclude_if_present: string
  one_file_system: boolean
  enabled: boolean
  // resume_interrupted: re-run a backup automatically when the agent reconnects
  // after having disconnected mid-run.
  resume_interrupted: boolean
  // Per-policy override of the global job_success / job_failure email and
  // webhook toggles.
  notify_on_success: NotifyOverride
  notify_on_failure: NotifyOverride
  // Healthchecks.io ping URL; empty = no pings. Only admins may change it.
  healthcheck_url: string
  // Transfer rate limits of the policy's backups in KiB/s (restic
  // --limit-upload / --limit-download); 0 = the agent's default.
  limit_upload_kib: number
  limit_download_kib: number
  // Staleness alert: -1 automatic (from the schedule), 0 off, else hours.
  // stale_limit_hours is the limit in effect (0 = not watched) and
  // stale_since when the current breach was reported (null if none).
  stale_after_hours: number
  stale_limit_hours: number
  stale_since: string | null
  // Automatic restore tests (ADR 0033): the size limit applies to the sample
  // of each snapshot. Only admins see and change the ping URL.
  restore_test_mode: RestoreTestMode
  restore_test_schedule: string
  restore_test_max_bytes: number
  restore_test_healthcheck_url: string
  // The worst of the last results of the enabled destinations, the end of the
  // most recent test, and since when every one of them has a test that passed
  // (null while one never did). Overdue: that is longer ago than the schedule
  // allows.
  last_restore_test_at: string | null
  last_restore_test_status: RestoreTestStatus | ''
  last_restore_test_passed_at: string | null
  restore_test_overdue: boolean
  destinations: PolicyDestination[]
  last_run_at: string | null
  next_run_at: string | null
  created_at: string
  updated_at: string
  // Latest backup runs, newest first (at most 5). Only the list endpoint
  // returns them; absent when the policy has never run.
  recent_jobs?: PolicyRecentJob[]
}

export interface PolicyRecentJob {
  id: string
  status: JobStatus
  created_at: string
  started_at: string | null
  ended_at: string | null
  destination_results?: DestinationResults
  partial?: boolean
}

// DestinationResults counts a job's results per destination. A job with
// partial: true failed on some destinations but succeeded on at least one,
// so a copy was made; its status stays 'failed'.
export interface DestinationResults {
  total: number
  succeeded: number
  failed: number
}

// ─── Job ──────────────────────────────────────────────────────────────────────

export interface JobDestination {
  id: string
  destination_id: string
  destination_name: string  // denormalized via JOIN in the API layer
  status: JobStatus
  snapshot_id: string       // opaque ID returned by the backup engine
  size_bytes: number        // total repository size after backup (SizeBytes in DB)
  started_at: string | null
  ended_at: string | null
  error: string
  // Set once a restore test job reported its result; error explains any
  // status but passed.
  restore_test?: RestoreTestResult
}

// JobDestinationCommand is the result of one command-type source's own
// restic invocation (backup --stdin-from-command) to one destination. A job
// can have several of these per destination — one per command source of the
// policy — distinct from the single regular backup result in JobDestination.
export interface JobDestinationCommand {
  id: string
  destination_id: string
  destination_name: string  // denormalized via JOIN in the API layer
  source_name: string
  status: JobStatus
  snapshot_id: string
  size_bytes: number
  started_at: string | null
  ended_at: string | null
  error: string
}

// JobRetentionTag is the result of one restic tag's own forget --prune sweep
// within a standalone retention job (type "retention"). A job can have
// several of these — one per policy attached to the destination, plus one
// per that policy's command sources.
interface JobRetentionTag {
  id: string
  tag: string
  status: JobStatus
  started_at: string | null
  ended_at: string | null
  error: string
}

export interface JobLog {
  id: string
  level: 'debug' | 'info' | 'warn' | 'error'
  message: string
  timestamp: string   // maps to Timestamp field in db.JobLog
}

export interface Job {
  id: string
  policy_id: string
  policy_name: string   // denormalized via JOIN in the API layer
  agent_id: string
  agent_name: string    // denormalized via JOIN in the API layer
  type: JobType
  status: JobStatus
  error: string
  started_at: string | null
  ended_at: string | null
  created_at: string
  // Populated only on GetByID (detail endpoint)
  destinations?: JobDestination[]
  command_sources?: JobDestinationCommand[]
  retention_tags?: JobRetentionTag[]
  // Absent for a job without destinations; see DestinationResults.
  destination_results?: DestinationResults
  partial?: boolean
  // params: the parameters of a job started from the GUI with options (a
  // repair's RepairParams, a check's CheckParams, a restore's
  // RestoreJobParams, a restore test's RestoreTestParams), null otherwise. requested_by: the email of the admin
  // who started it, '' for scheduled jobs.
  params?: RepairParams | CheckParams | RestoreJobParams | RestoreTestParams | null
  requested_by?: string
  // progress: the last progress the agent reported, on running jobs only
  // (absent until the first report, and after a server restart until the next).
  progress?: JobProgress
}

// JobProgress is how far a running job is, from the last restic event of its
// agent: progress on a running Job, and the payload of the job.progress
// messages the server publishes on the changes topic (at most once a second
// per job). percent_done is a 0 to 1 fraction: of the bytes for a backup, of
// the items of the current phase for a check.
export interface JobProgress {
  destination_id?: string
  source?: string // command source being run, absent for the regular sources
  percent_done: number
  bytes_done: number
  total_bytes: number
  files_done: number
  total_files: number
  seconds_elapsed: number
  seconds_remaining?: number // absent while restic has no estimate
  phase?: CheckProgressEvent['phase'] // integrity checks only
  upload_estimate?: UploadEstimate // backups with an upload limit only
  updated_at: string
}

// UploadEstimate is the agent's estimate of the upload of a backup that runs
// with an upload limit. restic reports the bytes it reads, not the bytes it
// uploads: the agent counts what each file added to the repository and
// assumes the upload runs at the limit. Every figure is an estimate.
export interface UploadEstimate {
  limit_bytes_per_second: number
  total_bytes: number // to upload, as far as restic has read
  bytes_done: number // estimated part of total_bytes uploaded
  seconds_remaining: number // estimated time the rest needs at the limit
}

export interface JobProgressPayload extends JobProgress {
  job_id: string
}

// ─── Repository repair (ADR 0026) ─────────────────────────────────────────────

export type RepairAction =
  | 'unlock'
  | 'repair-index'
  | 'repair-snapshots'
  | 'repair-packs'
  | 'find-packs'
  | 'check'

// Mirrors shared/repair.Params. repair-snapshots is a dry run unless apply
// is set.
export interface RepairParams {
  action: RepairAction
  read_all_packs?: boolean
  apply?: boolean
  forget?: boolean
  hosts?: string[]
  tags?: string[]
  snapshot_ids?: string[]
  pack_ids?: string[]
  read_data?: boolean
}

export interface RepairRequest extends RepairParams {
  // confirm: the destination's name, required for destructive actions.
  confirm?: string
}

export interface RepairResponse {
  job_id: string
  maintenance_started: boolean
}

// ─── Snapshot Browse ──────────────────────────────────────────────────────────

export interface SnapshotFileEntry {
  path: string
  type: 'file' | 'dir'
  size: number
  mtime: string
}

export interface SnapshotBrowseResponse {
  entries: SnapshotFileEntry[]
}

/** One snapshot of a file's history (GET /snapshots/{id}/versions). */
export interface FileVersion {
  snapshot_id: string
  restic_snapshot_id: string
  /** When the snapshot was taken. */
  created_at: string
  /** False when the snapshot does not hold the path. */
  present: boolean
  type?: 'file' | 'dir' | 'symlink' | string
  size: number
  /** The file's modification time in that snapshot. */
  mtime?: string
}

/** How a file differs between two snapshots (GET /snapshots/{id}/diff). */
export type DiffKind = 'added' | 'removed' | 'modified'

export interface DiffChange {
  path: string
  kind: DiffKind
  /** Type and sizes are looked up for the first changes only. */
  type?: string
  /** Size in the base snapshot. */
  size_before?: number
  /** Size in the target snapshot. */
  size_after?: number
}

/** restic diff's tally of one side: bytes count the data blobs, deduplicated. */
export interface DiffStats {
  files: number
  dirs: number
  bytes: number
}

export interface SnapshotRef {
  id: string
  restic_snapshot_id: string
  created_at: string
}

export interface SnapshotDiffResponse {
  base: SnapshotRef
  target: SnapshotRef
  diff: {
    /** Changed files in path order, capped; truncated says some were left out. */
    changes: DiffChange[]
    truncated: boolean
    /** Every changed file, by kind. */
    counts: Partial<Record<DiffKind, number>>
    added: DiffStats
    removed: DiffStats
  }
}

export interface FileVersionsResponse {
  path: string
  /** Every snapshot searched, newest first. */
  items: FileVersion[]
  /** Snapshots in the series; more than items when only the newest were searched. */
  total: number
}

// ─── Snapshot ─────────────────────────────────────────────────────────────────

// Space figures (GET /destinations/{id}/space and /policies/{id}/space).
// Sizes come from restic: logical_bytes is total_bytes_processed (what a
// restore writes), data_added and data_added_packed what snapshots added to
// the repository before and after compression. A ratio of 0 means unknown.
export interface SpaceTotals {
  snapshot_count: number
  summary_count: number
  logical_bytes: number
  data_added: number
  data_added_packed: number
}

export interface SpaceGrowth {
  method: 'history' | 'backups'
  bytes_per_day: number
  basis_days: number
}

export interface SizeSample {
  at: string
  size_bytes: number
}

export interface SpaceDay {
  day: string // YYYY-MM-DD, UTC
  snapshots: number
  logical_bytes: number
  data_added: number
  data_added_packed: number
}

// SpaceShare is one policy's part of a destination or one destination's part
// of a policy. id is empty for snapshots imported without a policy.
export interface SpaceShare {
  id: string
  name: string
  snapshot_count: number
  logical_bytes: number
  data_added: number
  data_added_packed: number
  latest_logical_bytes: number
  latest_at: string
}

export interface DestinationSpace extends SpaceTotals {
  stored_bytes: number
  stored_updated_at: string
  dedup_ratio: number
  compression_ratio: number
  growth: SpaceGrowth | null
  size_history: SizeSample[]
  added_by_day: SpaceDay[]
  policies: SpaceShare[]
  window_days: number
}

export interface BackupSpace {
  at: string
  destination_id: string
  destination_name: string
  logical_bytes: number
  data_added: number
  data_added_packed: number
  has_summary: boolean
}

export interface PolicySpace extends SpaceTotals {
  dedup_ratio: number
  compression_ratio: number
  growth: SpaceGrowth | null
  backups: BackupSpace[]
  added_by_day: SpaceDay[]
  destinations: SpaceShare[]
  window_days: number
}

export interface Snapshot {
  id: string
  policy_id: string | null
  policy_name: string
  destination_id: string
  destination_name: string
  destination_type: string
  // destination_deleted: the destination was deleted and its stored
  // credentials were erased — a restore must supply them again, and browse /
  // download are unavailable.
  destination_deleted: boolean
  // repo_password_required: a restore of a deleted destination must also
  // supply the restic repository password (no live policy holds it).
  repo_password_required: boolean
  agent_id: string
  agent_name: string
  job_id: string | null
  restic_snapshot_id: string
  size_bytes: number
  tags: string
  hostname: string
  is_imported: boolean
  created_at: string
  // paths are the absolute paths the snapshot was taken of, as restic lists
  // them (Windows drives as /C/...). Empty when unknown.
  paths: string[]
  // summary is null when the restic summary of the snapshot is unknown: the
  // record predates it and no snapshot sync has filled it in yet, or the
  // snapshot was made by restic < 0.17.
  summary: SnapshotSummary | null
  // unusual says why the snapshot looks very different from the usual ones of
  // its policy; null when it does not. accepted_at is when an admin reviewed it.
  unusual?: (UnusualFinding & { accepted_at: string | null }) | null
  // pin says who pinned the snapshot, when and why; null when it is not
  // pinned. Retention never forgets a pinned snapshot.
  pin?: { at: string; by: string; note: string } | null
}

// UnusualFinding is what makes a snapshot unusual (server/internal/unusual).
export interface UnusualFinding {
  reasons: string[]
  files: number
  usual_files: number
  bytes: number
  usual_bytes: number
  // Share of the data that was new to the repository.
  new_data_percent: number
  usual_new_data_percent: number
}

// SnapshotSummary is the statistics restic records about a snapshot. What it
// added after compression is Snapshot.size_bytes.
export interface SnapshotSummary {
  backup_start: string
  backup_end: string
  // Files compared with the parent snapshot.
  files_new: number
  files_changed: number
  files_unmodified: number
  // Number and logical size of the files the backup read.
  total_files_processed: number
  total_bytes_processed: number
  // Added to the repository after deduplication, before compression.
  data_added: number
}

// ─── Notification ─────────────────────────────────────────────────────────────

// Notification mirrors the notificationResponse JSON shape returned by
// GET /api/v1/notifications.
export interface Notification {
  id: string
  type: string       // "job_success" | "job_failure" | "agent_offline" | "policy_stale" | ...
  title: string
  body: string
  payload: string    // JSON string with extra event context
  read_at: string | null
  created_at: string
}

// ─── Settings ─────────────────────────────────────────────────────────────────

// SMTPSettings maps to the smtp.* keys in the settings table.
export interface SMTPSettings {
  configured: boolean // false until SMTP settings are saved; the rest is then empty
  host: string
  port: number
  username: string
  password: string // write-only — always returned masked from the API
  from: string
  from_name: string // optional sender display name; defaults to "Arkeep" when empty
  tls: boolean
  recipients: string[] // explicit email recipient list; empty = all active admins
}

// WebhookSettings maps to the webhook.* keys in the settings table.
export interface WebhookSettings {
  configured: boolean // false until a webhook is saved; the rest is then empty
  url: string
  secret: string // HMAC signing secret — write-only, returned masked
  enabled: boolean
}

// NotificationProviderPriorities is the priority sent with each event type;
// empty leaves the service default.
export interface NotificationProviderPriorities {
  job_success: string
  job_failure: string
  agent_offline: string
  agent_online: string
}

// NotificationProvider is a push or chat service (Gotify, Telegram...) events
// are sent to. Secret fields are write-only: secrets_set lists those stored.
export interface NotificationProvider {
  id: string
  name: string
  type: string
  enabled: boolean
  config: Record<string, string>
  secrets_set: string[]
  priorities: NotificationProviderPriorities
  created_at: string
  updated_at: string
}

// NotificationSettings controls which event types trigger external delivery
// (email + webhook). In-app notifications are always shown regardless.
export interface NotificationSettings {
  job_success: boolean
  job_failure: boolean
  agent_offline: boolean
  agent_online: boolean
  // Event notifications by email; the webhook has its own switch.
  email_enabled: boolean
  // How often the job report email is sent, and the time of the daily,
  // weekly and monthly one ("HH:MM" in the server's time zone).
  report_frequency: ReportFrequency
  report_time: string
  // The minute past the hour of the hourly report, 0 to 59.
  report_minute: number
  // The day of the weekly report, 0 (Sunday) to 6.
  report_weekday: number
  // The day of the month of the monthly report, 1 to 28.
  report_day: number
  // The server's time zone (e.g. "CET"), read-only.
  server_timezone: string
}

export type ReportFrequency = 'off' | 'hourly' | 'daily' | 'weekly' | 'monthly'

// LogRetentionSettings controls automatic pruning of job_logs rows. Days are
// counted from each log line's timestamp; 0 means "keep forever" (disabled).
export interface LogRetentionSettings {
  info_days: number
  warn_error_days: number
}

// SelfBackupSettings is the server self-backup configuration (ADR 0100).
export interface SelfBackupSettings {
  enabled: boolean
  destination_id: string | null
  schedule: string
  keep_last: number
  // stream_timeout_minutes bounds one archive stream; 0 means the default
  // (240).
  stream_timeout_minutes: number
  configured_at?: string
}

// SelfBackupKey is one archive key, without its secret. tag marks the
// snapshots encrypted to it.
export interface SelfBackupKey {
  fingerprint: string
  public_key: string
  created_at: string
  current: boolean
  tag: string
}

// SelfBackupStatus is GET /api/v1/settings/self-backup: the settings, the
// outcome of the latest run and whether one is overdue.
export interface SelfBackupStatus extends SelfBackupSettings {
  last_run_at: string | null
  last_status: '' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'
  last_error: string
  last_job_id: string
  last_success_at: string | null
  // failing: the last run failed, was cancelled or was interrupted.
  failing: boolean
  supported: boolean
  unsupported_reason?: string
  driver: string
  destination_name: string
  agent_name: string
  agent_problem: string
  next_run_at: string | null
  overdue: boolean
  // archive_public_key is the age recipient new archives are encrypted to,
  // empty before the first key; archive_keys counts every key the kit carries.
  archive_public_key: string
  archive_keys: number
  max_archive_keys: number
  keys: SelfBackupKey[]
}

// RecoveryKitStatus is GET /api/v1/settings/recovery-kit. stale is true when
// a destination, repository password or the server key changed after the
// last export.
export interface RecoveryKitStatus {
  generated: boolean
  generated_at?: string
  generated_by?: string
  stale: boolean
  // second_factor_required: the export must carry the current TOTP code.
  second_factor_required: boolean
  // export_blocked_until is set while the account may not export because
  // its two-factor authentication was turned off recently.
  export_blocked_until?: string
}

// JobQueueSettings configures the destination queue: how long a job may wait
// for a busy destination before it is failed. 0 disables the timeout.
export interface JobQueueSettings {
  timeout_minutes: number
}
// SnapshotSyncSettings controls the periodic sync of every destination's
// snapshot records with its repository. 0 means disabled.
export interface SnapshotSyncSettings {
  interval_hours: number
}

// OIDCProvider maps to the oidc_providers table (admin settings view).
// callback_url is computed server-side and returned read-only — copy it into
// the identity provider's allowed redirect URIs.
export interface OIDCProvider {
  id: string
  name: string
  issuer: string
  client_id: string
  callback_url: string // read-only, computed by the server
  scopes: string
  enabled: boolean
  groups_claim: string // claim holding the user's groups
  allowed_groups: string // comma-separated; empty = every user of the IdP
  admin_groups: string // comma-separated; empty = roles managed in Arkeep
  session_max_hours: number // 1–168, hours before signing in at the IdP again
  created_at: string
  updated_at: string
}

// OIDCProviderSummary is the minimal shape returned by the public
// GET /api/v1/auth/oidc/providers endpoint used by the login page.
export interface OIDCProviderSummary {
  id: string
  name: string
}

// ImportDestinationRequest is sent to POST /api/v1/destinations/{id}/import.
export interface ImportDestinationRequest {
  agent_id: string
  repo_password: string
}

// ImportDestinationResponse is returned by the import endpoint.
// found is what the repository holds, imported were newly recorded, skipped
// were already known for this destination, and failed could not be recorded.
export interface ImportDestinationResponse {
  found: number
  imported: number
  skipped: number
  failed: number
}

// SyncDestinationResponse is returned by POST /api/v1/destinations/{id}/sync.
// found is what the repository holds, imported were newly recorded, removed
// were records of snapshots no longer in the repository, and failed could not
// be recorded.
export interface SyncDestinationResponse {
  found: number
  imported: number
  removed: number
  failed: number
}

// CreateDestinationResponse is returned by POST /api/v1/destinations.
// The import field is present only when import_agent_id was supplied in the request.
export interface CreateDestinationResponse extends Destination {
  import?: ImportDestinationResponse
}

// ─── API request / response shapes ───────────────────────────────────────────

// Standard paginated list envelope
export interface PaginatedResponse<T> {
  items: T[]
  total: number
}

export interface TokenResponse {
  // Absent when two_factor_required is true — the password was correct but a
  // second factor is still outstanding.
  access_token?: string
  expires_in?: number
  two_factor_required?: boolean
  // The account must set a new password before a session is issued; the
  // challenge_token goes to /auth/login/password with it.
  password_change_required?: boolean
  challenge_token?: string
}

export interface RestoreResponse {
  job_id: string
}

// ─── Restore options and preview ─────────────────────────────────────────────

// OverwriteMode is restic restore --overwrite: what happens to a file that
// already exists at the target.
export type OverwriteMode = 'always' | 'if-changed' | 'if-newer' | 'never'

// RestoreOptions are the optional restic restore flags of a restore request.
export interface RestoreOptions {
  overwrite?: OverwriteMode
  // delete: remove files the snapshot does not hold from the restored
  // folders, so they match the snapshot exactly.
  delete?: boolean
  // verify: read every restored file back and check it.
  verify?: boolean
}

// RestoreAction is what a restore does with one file.
export type RestoreAction = 'restored' | 'updated' | 'unchanged' | 'deleted'

export interface RestorePreviewItem {
  action: RestoreAction
  path: string
  size: number
}

// RestorePreview is the answer of POST /snapshots/{id}/restore/preview: what
// the restore would do, from restic restore --dry-run. files and bytes count
// every file per action; items is a sample of up to 50 files per action.
export interface RestorePreview {
  files: Partial<Record<RestoreAction, number>>
  bytes: Partial<Record<RestoreAction, number>>
  items: RestorePreviewItem[]
  truncated: boolean
  // warnings are paths an in-place restore leaves out.
  warnings: string[]
  summary: {
    total_files: number
    files_restored: number
    files_skipped: number
    files_deleted: number
    total_bytes: number
    bytes_restored: number
    bytes_skipped: number
  }
}

// RestoreJobParams are the parameters a restore job records (Job.params).
export interface RestoreJobParams extends RestoreOptions {
  target_path: string
  // paths: how many files and folders were selected, 0 for the whole snapshot.
  paths: number
}

export interface TriggerResponse {
  job_id: string
}

export interface VersionInfo {
  server_version: string
  latest_version: string
  update_available: boolean
}

// ResticProgressEvent is emitted by restic --json during backup/restore and
// arrives on the WebSocket as a log message whose message field is JSON.
export interface ResticProgressEvent {
  message_type: 'status' | 'summary' | 'error'
  percent_done: number
  files_new: number
  files_done: number
  bytes_done: number
  total_files: number
  total_bytes: number
  snapshot_id?: string
  total_bytes_processed?: number
  data_added?: number
  // Status events only: restic's own timing and estimate, the files it is
  // reading now, and how many it could not read so far.
  seconds_elapsed?: number
  seconds_remaining?: number
  current_files?: string[]
  error_count?: number
  // Added by the agent: the destination being written, and the command
  // source being run (absent for the regular sources). Older agents send
  // neither.
  destination_id?: string
  source?: string
  // Added by the agent to the status events of a backup with an upload limit.
  upload_estimate?: UploadEstimate
}

// CheckProgressEvent is sent by the agent during an integrity check (#550) and
// arrives like a ResticProgressEvent. restic check reports no progress in JSON,
// so the agent builds it from restic's text output.
export interface CheckProgressEvent {
  message_type: 'check_status'
  phase: 'index' | 'packs' | 'structure' | 'data'
  done: number
  total: number // 0 when restic does not know it
  unit: string // what restic counts: "snapshots" or "packs"
}

// ─── WebSocket message payloads ───────────────────────────────────────────────
// These types describe the `payload` field of WSMessage for each topic type.
// They are used in conjunction with services/websocket.ts.

export interface JobStatusPayload {
  job_id: string
  status: JobStatus
  error?: string
  started_at?: string
  finished_at?: string
}

export interface JobLogPayload {
  job_id: string
  level: JobLog['level']
  message: string
  timestamp: string
}

// WSNotificationPayload is the shape of msg.payload when msg.type === 'notification'.
// The server sends the notification fields directly (not wrapped in a 'notification' key).
// The payload field here is an object (not a JSON string like in the REST response).
export interface WSNotificationPayload {
  id: string
  type: string
  title: string
  body: string
  payload: Record<string, unknown>
  created_at: string
}

// AuditLog represents a single admin-action audit record returned by
// GET /api/v1/audit. The details field is a JSON object whose
// shape varies by action type (e.g. policy events include "name",
// auth events include "email").
export interface AuditLog {
  id: string
  user_id: string
  user_email: string
  action: string
  resource_type: string
  resource_id: string
  details: Record<string, unknown>
  ip_address: string
  created_at: string
  // The API token the request was made with; null and '' for a session.
  api_token_id: string | null
  api_token_name: string
}

// Standard response envelope returned by all server endpoints via Ok()
export interface ApiResponse<T> {
  data: T
}