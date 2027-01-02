package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/healthcheck"
	"github.com/arkeep-io/arkeep/server/internal/policyutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/restoretestscheduler"
	"github.com/arkeep-io/arkeep/server/internal/scheduler"
	"github.com/arkeep-io/arkeep/server/internal/staleness"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// PolicyHandler groups all policy-related HTTP handlers.
type PolicyHandler struct {
	repo      repositories.PolicyRepository
	agentRepo repositories.AgentRepository
	jobRepo   repositories.JobRepository
	destRepo  repositories.DestinationRepository
	scheduler *scheduler.Scheduler
	// restoreTests may be nil: restore tests then cannot be run.
	restoreTests *restoretestscheduler.RestoreTestScheduler
	pinger       *healthcheck.Pinger // may be nil
	auditRepo    repositories.AuditRepository
	logger       *zap.Logger
}

// NewPolicyHandler creates a new PolicyHandler.
func NewPolicyHandler(repo repositories.PolicyRepository, agentRepo repositories.AgentRepository, jobRepo repositories.JobRepository, destRepo repositories.DestinationRepository, sched *scheduler.Scheduler, restoreTests *restoretestscheduler.RestoreTestScheduler, pinger *healthcheck.Pinger, auditRepo repositories.AuditRepository, logger *zap.Logger) *PolicyHandler {
	return &PolicyHandler{
		repo:      repo,
		agentRepo: agentRepo,
		jobRepo:   jobRepo,
		destRepo:  destRepo,
		scheduler: sched,

		restoreTests: restoreTests,
		pinger:       pinger,
		auditRepo:    auditRepo,
		logger:       logger.Named("policy_handler"),
	}
}

// -----------------------------------------------------------------------------
// Response types
// -----------------------------------------------------------------------------

// policyDestinationResponse represents a single destination entry in a policy.
type policyDestinationResponse struct {
	ID              string `json:"id"`
	DestinationID   string `json:"destination_id"`
	DestinationName string `json:"destination_name"`
	Priority        int    `json:"priority"`
	// LastRestoreTest* describe the last restore test of the policy on this
	// destination (ADR 0033): the status is passed, skipped_size,
	// skipped_disk or failed, "" when there was none.
	LastRestoreTestAt       *string `json:"last_restore_test_at"`
	LastRestoreTestStatus   string  `json:"last_restore_test_status"`
	LastRestoreTestJobID    string  `json:"last_restore_test_job_id"`
	LastRestoreTestPassedAt *string `json:"last_restore_test_passed_at"`
}

// policyResponse is the JSON representation of a policy.
// RepoPassword is intentionally omitted — it is write-only.
type policyResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	AgentID         string `json:"agent_id"`
	AgentName       string `json:"agent_name"`
	Schedule        string `json:"schedule"`
	Enabled         bool   `json:"enabled"`
	Sources         string `json:"sources"`
	HookPreBackup   string `json:"hook_pre_backup"`
	HookPostBackup  string `json:"hook_post_backup"`
	ExcludePatterns string `json:"exclude_patterns"`
	// ExcludeCaches, ExcludeIfPresent (JSON array) and OneFileSystem map to
	// restic's --exclude-caches, --exclude-if-present and --one-file-system.
	ExcludeCaches    bool   `json:"exclude_caches"`
	ExcludeIfPresent string `json:"exclude_if_present"`
	OneFileSystem    bool   `json:"one_file_system"`
	// ResumeInterrupted: resume a backup automatically when the agent reconnects
	// after having disconnected mid-run.
	ResumeInterrupted bool   `json:"resume_interrupted"`
	NotifyOnSuccess   string `json:"notify_on_success"`
	NotifyOnFailure   string `json:"notify_on_failure"`
	HealthcheckURL    string `json:"healthcheck_url"`
	// LimitUploadKiB / LimitDownloadKiB: transfer rate limits of the
	// policy's backups in KiB/s; 0 keeps the agent's default.
	LimitUploadKiB   int `json:"limit_upload_kib"`
	LimitDownloadKiB int `json:"limit_download_kib"`
	// StaleAfterHours is the staleness alert setting (-1 automatic, 0 off,
	// else hours), StaleLimitHours the limit in effect in hours (0 when the
	// policy is not watched) and StaleSince when the current breach was
	// reported (null if none).
	StaleAfterHours int     `json:"stale_after_hours"`
	StaleLimitHours int     `json:"stale_limit_hours"`
	StaleSince      *string `json:"stale_since"`
	// RestoreTestMode (off, restore or restore_verify), RestoreTestSchedule
	// (cron), RestoreTestMaxBytes (size limit of the sample restored from each
	// snapshot) and RestoreTestHealthcheckURL are the settings of the
	// automatic restore tests (ADR 0033).
	RestoreTestMode           string `json:"restore_test_mode"`
	RestoreTestSchedule       string `json:"restore_test_schedule"`
	RestoreTestMaxBytes       int64  `json:"restore_test_max_bytes"`
	RestoreTestHealthcheckURL string `json:"restore_test_healthcheck_url"`
	// LastRestoreTestStatus is the worst of the last results of the policy's
	// enabled destinations ("" when there is none), LastRestoreTestAt the end
	// of the most recent test, and LastRestoreTestPassedAt since when every
	// one of them has a test that passed (null while one never did).
	LastRestoreTestAt       *string `json:"last_restore_test_at"`
	LastRestoreTestStatus   string  `json:"last_restore_test_status"`
	LastRestoreTestPassedAt *string `json:"last_restore_test_passed_at"`
	// RestoreTestOverdue is true when that is longer ago than the schedule
	// allows, with one missed run tolerated.
	RestoreTestOverdue bool                        `json:"restore_test_overdue"`
	Destinations       []policyDestinationResponse `json:"destinations"`
	LastRunAt          *string                     `json:"last_run_at"`
	NextRunAt          *string                     `json:"next_run_at"`
	CreatedAt          string                      `json:"created_at"`
	// RecentJobs holds the policy's latest backup runs, newest first. Only
	// the list endpoint fills it; it is omitted elsewhere.
	RecentJobs []policyRecentJobResponse `json:"recent_jobs,omitempty"`
}

// recentJobsPerPolicy is how many of a policy's latest backup runs the
// policies list returns, for the run history shown next to each policy.
const recentJobsPerPolicy = 5

// policyRecentJobResponse is a compact view of one of a policy's recent
// backup jobs: enough to show its outcome and link to it.
// Partial is true for a failed run that still succeeded on at least one
// destination (see jobResponse).
type policyRecentJobResponse struct {
	ID                 string                      `json:"id"`
	Status             string                      `json:"status"`
	CreatedAt          string                      `json:"created_at"`
	StartedAt          *string                     `json:"started_at"`
	EndedAt            *string                     `json:"ended_at"`
	DestinationResults *destinationResultsResponse `json:"destination_results,omitempty"`
	Partial            bool                        `json:"partial"`
}

func recentJobToResponse(j *db.Job, results repositories.DestinationResults) policyRecentJobResponse {
	resp := policyRecentJobResponse{
		ID:        j.ID.String(),
		Status:    j.Status,
		CreatedAt: j.CreatedAt.UTC().Format(time.RFC3339),
	}
	if results.Total > 0 {
		resp.DestinationResults = &destinationResultsResponse{
			Total:     results.Total,
			Succeeded: results.Succeeded,
			Failed:    results.Failed,
		}
		resp.Partial = results.Partial(j.Status)
	}
	if j.StartedAt != nil {
		s := j.StartedAt.UTC().Format(time.RFC3339)
		resp.StartedAt = &s
	}
	if j.EndedAt != nil {
		s := j.EndedAt.UTC().Format(time.RFC3339)
		resp.EndedAt = &s
	}
	return resp
}

// policyToResponse converts a db.Policy and its associated PolicyDestination
// slice to a policyResponse. The destinations are passed separately because
// they are no longer embedded in the Policy struct (see db/models.go).
// agentName is passed in from the caller to avoid an extra DB lookup per policy.
func policyToResponse(p *db.Policy, destinations []repositories.PolicyDestinationWithName, agentName string) policyResponse {
	resp := policyResponse{
		ID:                p.ID.String(),
		Name:              p.Name,
		AgentID:           p.AgentID.String(),
		AgentName:         agentName,
		Schedule:          p.Schedule,
		Enabled:           p.Enabled,
		Sources:           p.Sources,
		HookPreBackup:     p.HookPreBackup,
		HookPostBackup:    p.HookPostBackup,
		ExcludePatterns:   p.ExcludePatterns,
		ExcludeCaches:     p.ExcludeCaches,
		ExcludeIfPresent:  p.ExcludeIfPresent,
		OneFileSystem:     p.OneFileSystem,
		ResumeInterrupted: p.ResumeInterrupted,
		NotifyOnSuccess:   p.NotifyOnSuccess,
		NotifyOnFailure:   p.NotifyOnFailure,
		HealthcheckURL:    p.HealthcheckURL,
		LimitUploadKiB:    p.LimitUploadKiB,
		LimitDownloadKiB:  p.LimitDownloadKiB,
		StaleAfterHours:   p.StaleAfterHours,
		StaleSince:        formatOptionalTime(p.StaleSince),

		RestoreTestMode:           p.RestoreTestMode,
		RestoreTestSchedule:       p.RestoreTestSchedule,
		RestoreTestMaxBytes:       p.RestoreTestMaxBytes,
		RestoreTestHealthcheckURL: p.RestoreTestHealthcheckURL,
		Destinations:              make([]policyDestinationResponse, len(destinations)),
		CreatedAt:                 p.CreatedAt.UTC().Format(time.RFC3339),
	}
	if p.Enabled {
		resp.StaleLimitHours = hours(staleness.Limit(p.StaleAfterHours, p.Schedule, time.Local, time.Now()))
	}

	for i, pd := range destinations {
		resp.Destinations[i] = policyDestinationResponse{
			ID:              pd.ID.String(),
			DestinationID:   pd.DestinationID.String(),
			DestinationName: pd.DestinationName,
			Priority:        pd.Priority,

			LastRestoreTestAt:       formatOptionalTime(pd.LastRestoreTestAt),
			LastRestoreTestStatus:   pd.LastRestoreTestStatus,
			LastRestoreTestJobID:    uuidString(pd.LastRestoreTestJobID),
			LastRestoreTestPassedAt: formatOptionalTime(pd.LastRestoreTestPassedAt),
		}
	}
	resp.setRestoreTests(p, destinations, time.Now())

	if p.LastRunAt != nil {
		s := p.LastRunAt.UTC().Format(time.RFC3339)
		resp.LastRunAt = &s
	}
	// A disabled policy has no next run, whatever was stored before it was
	// disabled (issue #321).
	if p.Enabled && p.NextRunAt != nil {
		s := p.NextRunAt.UTC().Format(time.RFC3339)
		resp.NextRunAt = &s
	}

	return resp
}

// setRestoreTests fills in what the last restore tests of the policy's
// destinations say about the policy as a whole.
func (resp *policyResponse) setRestoreTests(p *db.Policy, destinations []repositories.PolicyDestinationWithName, now time.Time) {
	sum := restoretestscheduler.Summarize(destinations)
	resp.LastRestoreTestStatus = sum.Status
	resp.LastRestoreTestAt = formatOptionalTime(sum.TestedAt)
	resp.LastRestoreTestPassedAt = formatOptionalTime(sum.PassedAt)
	if restoretestscheduler.Scheduled(p) && sum.PassedAt != nil {
		limit := staleness.Limit(db.StaleAuto, p.RestoreTestSchedule, time.Local, now)
		resp.RestoreTestOverdue = limit > 0 && now.Sub(*sum.PassedAt) > limit
	}
}

// forReader removes from a policy response what only admins may read: the
// hook commands, the commands of command sources and the healthcheck URLs.
// Hooks and command sources often carry database passwords inline, and the
// Healthchecks.io ping URL is itself the credential that reports a backup's
// outcome. The read-only user role still sees which sources a policy has.
func (resp policyResponse) forReader(r *http.Request) policyResponse {
	if isAdmin(r) {
		return resp
	}
	resp.HookPreBackup = ""
	resp.HookPostBackup = ""
	resp.HealthcheckURL = ""
	resp.RestoreTestHealthcheckURL = ""
	resp.Sources = policyutil.WithoutCommands(resp.Sources)
	return resp
}

// listPoliciesResponse wraps a paginated list of policies.
type listPoliciesResponse struct {
	Items []policyResponse `json:"items"`
	Total int64            `json:"total"`
}

// -----------------------------------------------------------------------------
// Handlers
// -----------------------------------------------------------------------------

// List handles GET /api/v1/policies.
// Destinations are left out of the list; only the summary of their restore
// tests is in it.
// Use GET /api/v1/policies/{id} to retrieve a single policy with destinations.
// Supports ?sort= (name, agent, status) with ?order=desc.
func (h *PolicyHandler) List(w http.ResponseWriter, r *http.Request) {
	opts := sortedPaginationOpts(r)

	policies, total, err := h.repo.List(r.Context(), opts)
	if err != nil {
		h.logger.Error("failed to list policies", zap.Error(err))
		ErrInternal(w)
		return
	}

	// Build a deduplicated set of agent IDs, then fetch their names in one
	// query to avoid N+1 lookups while keeping the list endpoint fast.
	agentNameByID := make(map[string]string, len(policies))
	for i := range policies {
		agentNameByID[policies[i].AgentID.String()] = ""
	}
	for agentID := range agentNameByID {
		id, err := uuid.Parse(agentID)
		if err != nil {
			continue
		}
		if agent, err := h.agentRepo.GetByID(r.Context(), id); err == nil {
			agentNameByID[agentID] = agent.Name
		}
	}

	// The latest runs of the whole page of policies, in one query.
	policyIDs := make([]uuid.UUID, len(policies))
	for i := range policies {
		policyIDs[i] = policies[i].ID
	}
	recentJobs, err := h.jobRepo.ListRecentBackupsByPolicies(r.Context(), policyIDs, recentJobsPerPolicy)
	if err != nil {
		h.logger.Error("failed to list recent policy jobs", zap.Error(err))
		ErrInternal(w)
		return
	}

	// Their destination counts tell a partial success from a failure.
	var recentIDs []uuid.UUID
	for _, jobs := range recentJobs {
		for k := range jobs {
			recentIDs = append(recentIDs, jobs[k].ID)
		}
	}
	recentResults, err := h.jobRepo.CountDestinationResults(r.Context(), recentIDs)
	if err != nil {
		h.logger.Error("failed to count recent policy job results", zap.Error(err))
		ErrInternal(w)
		return
	}

	destinations, err := h.repo.ListDestinationsByPolicies(r.Context(), policyIDs)
	if err != nil {
		h.logger.Error("failed to list the destinations of policies", zap.Error(err))
		ErrInternal(w)
		return
	}

	now := time.Now()
	items := make([]policyResponse, len(policies))
	for i := range policies {
		items[i] = policyToResponse(&policies[i], nil, agentNameByID[policies[i].AgentID.String()]).forReader(r)
		items[i].setRestoreTests(&policies[i], destinations[policies[i].ID], now)
		jobs := recentJobs[policies[i].ID]
		items[i].RecentJobs = make([]policyRecentJobResponse, len(jobs))
		for k := range jobs {
			items[i].RecentJobs[k] = recentJobToResponse(&jobs[k], recentResults[jobs[k].ID])
		}
	}

	Ok(w, listPoliciesResponse{Items: items, Total: total})
}

// createPolicyRequest is the JSON body expected by POST /api/v1/policies.
type createPolicyRequest struct {
	Name         string `json:"name"`
	AgentID      string `json:"agent_id"`
	Schedule     string `json:"schedule"`
	Sources      string `json:"sources"` // JSON array
	RepoPassword string `json:"repo_password"`
	// UseDestinationPassword, when true, ignores RepoPassword and resolves the
	// policy's password server-side from the selected destinations' own stored
	// password instead — set when they were imported from a pre-existing
	// repository (Destination.RepoPassword). Avoids making the user retype a
	// secret the server already has, and avoids ever sending it back to the
	// browser to pre-fill.
	UseDestinationPassword bool   `json:"use_destination_password"`
	HookPreBackup          string `json:"hook_pre_backup"`
	HookPostBackup         string `json:"hook_post_backup"`
	ExcludePatterns        string `json:"exclude_patterns"` // JSON array
	// ExcludeCaches and OneFileSystem are optional: omitted means off.
	ExcludeCaches    bool   `json:"exclude_caches"`
	ExcludeIfPresent string `json:"exclude_if_present"` // JSON array of "filename[:header]"
	OneFileSystem    bool   `json:"one_file_system"`
	// ResumeInterrupted is optional: omitted means enabled, which is the useful
	// default for the laptop case this exists for.
	ResumeInterrupted *bool `json:"resume_interrupted"`
	// NotifyOnSuccess / NotifyOnFailure are optional: omitted means inherit the
	// global notification settings.
	NotifyOnSuccess string `json:"notify_on_success"`
	NotifyOnFailure string `json:"notify_on_failure"`
	// HealthcheckURL is an optional Healthchecks.io ping URL (admin only).
	HealthcheckURL string `json:"healthcheck_url"`
	// LimitUploadKiB / LimitDownloadKiB are optional transfer rate limits in
	// KiB/s: omitted or 0 keeps the agent's default.
	LimitUploadKiB   int `json:"limit_upload_kib"`
	LimitDownloadKiB int `json:"limit_download_kib"`
	// StaleAfterHours is optional: omitted means automatic (db.StaleAuto),
	// derived from the schedule.
	StaleAfterHours *int                      `json:"stale_after_hours"`
	Destinations    []destinationEntryRequest `json:"destinations"`
	restoreTestRequest
}

// restoreTestRequest holds the restore test settings of a create or update
// request. All are optional: on create, an omitted mode means
// restoretest.ModeRestore, so that a new policy is tested weekly; on update,
// omitted means unchanged.
type restoreTestRequest struct {
	Mode     *string `json:"restore_test_mode"`
	Schedule *string `json:"restore_test_schedule"`
	MaxBytes *int64  `json:"restore_test_max_bytes"`
	// HealthcheckURL is an optional Healthchecks.io ping URL (admin only).
	HealthcheckURL *string `json:"restore_test_healthcheck_url"`
}

// applyRestoreTests validates the settings and writes them to p. Turning the
// tests on without a schedule gives them restoretestscheduler.DefaultSchedule.
func (req restoreTestRequest) applyRestoreTests(p *db.Policy) error {
	if req.Mode != nil {
		p.RestoreTestMode = *req.Mode
	}
	if req.Schedule != nil {
		p.RestoreTestSchedule = *req.Schedule
	}
	if req.MaxBytes != nil {
		p.RestoreTestMaxBytes = *req.MaxBytes
	}
	if req.HealthcheckURL != nil {
		if *req.HealthcheckURL != "" {
			if err := healthcheck.ValidateURL(*req.HealthcheckURL); err != nil {
				return fmt.Errorf("restore_test_healthcheck_url: %w", err)
			}
		}
		p.RestoreTestHealthcheckURL = *req.HealthcheckURL
	}

	switch p.RestoreTestMode {
	case restoretest.ModeOff:
	case restoretest.ModeRestore, restoretest.ModeRestoreVerify:
		p.RestoreTestSchedule = cmp.Or(p.RestoreTestSchedule, restoretestscheduler.DefaultSchedule)
	default:
		return fmt.Errorf("restore_test_mode must be one of %q, %q, %q", restoretest.ModeOff, restoretest.ModeRestore, restoretest.ModeRestoreVerify)
	}
	if p.RestoreTestSchedule != "" {
		if err := validateSchedule(p.RestoreTestSchedule); err != nil {
			return fmt.Errorf("restore_test_schedule: %w", err)
		}
	}
	if p.RestoreTestMaxBytes < restoretestscheduler.MinMaxBytes || p.RestoreTestMaxBytes > restoretestscheduler.MaxMaxBytes {
		return fmt.Errorf("restore_test_max_bytes must be between %d and %d", restoretestscheduler.MinMaxBytes, restoretestscheduler.MaxMaxBytes)
	}
	return nil
}

// destinationEntryRequest represents a single destination entry in a create/update request.
type destinationEntryRequest struct {
	DestinationID string `json:"destination_id"`
	Priority      int    `json:"priority"`
}

// Create handles POST /api/v1/policies.
// Creates the policy, its destination associations, and registers it with
// the scheduler if enabled.
func (h *PolicyHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createPolicyRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	if err := validateCreatePolicy(&req); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}

	// Policy writes are admin-only at the router, so the field gates below
	// cannot fire today. They are kept so that hooks, command sources and the
	// healthcheck URL stay admin-only if policy writes are ever reopened to
	// non-admins (e.g. per-agent permissions).

	// Hook commands execute with agent privileges — only admins may set them.
	if (req.HookPreBackup != "" || req.HookPostBackup != "") && !isAdmin(r) {
		ErrForbidden(w)
		return
	}

	// Sources also execute with agent privileges (restic's --password-command
	// can be smuggled in via an unvalidated source entry), so
	// validateCreatePolicy rejects flag-like entries for every caller, admin
	// included.
	//
	// A "command" source runs an arbitrary shell command with agent
	// privileges, the same trust class as a hook, so it gets the same gate.
	if policyHasCommandSource(req.Sources) && !isAdmin(r) {
		ErrForbidden(w)
		return
	}

	// The server sends requests to the ping URL, from inside the network it runs
	// in — only admins may point it somewhere.
	if (req.HealthcheckURL != "" || req.restoreTestRequest.HealthcheckURL != nil) && !isAdmin(r) {
		ErrForbidden(w)
		return
	}

	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		ErrBadRequest(w, "agent_id must be a valid UUID")
		return
	}

	dests, ok := h.policyDestinations(w, r, req.Destinations)
	if !ok {
		return
	}

	repoPassword := req.RepoPassword
	if req.UseDestinationPassword {
		resolved, err := h.resolveDestinationPassword(r.Context(), req.Destinations)
		if err != nil {
			ErrBadRequest(w, err.Error())
			return
		}
		repoPassword = resolved
	}

	policy := &db.Policy{
		Name:              req.Name,
		AgentID:           agentID,
		Schedule:          req.Schedule,
		Enabled:           true,
		Sources:           req.Sources,
		RepoPassword:      db.EncryptedString(repoPassword),
		HookPreBackup:     req.HookPreBackup,
		HookPostBackup:    req.HookPostBackup,
		ExcludePatterns:   normalizeJSONArray(req.ExcludePatterns),
		ExcludeCaches:     req.ExcludeCaches,
		ExcludeIfPresent:  normalizeJSONArray(req.ExcludeIfPresent),
		OneFileSystem:     req.OneFileSystem,
		ResumeInterrupted: req.ResumeInterrupted == nil || *req.ResumeInterrupted,
		NotifyOnSuccess:   req.NotifyOnSuccess,
		NotifyOnFailure:   req.NotifyOnFailure,
		HealthcheckURL:    req.HealthcheckURL,
		LimitUploadKiB:    req.LimitUploadKiB,
		LimitDownloadKiB:  req.LimitDownloadKiB,
		StaleAfterHours:   db.StaleAuto,

		RestoreTestMode:     restoretest.ModeRestore,
		RestoreTestMaxBytes: restoretest.DefaultMaxBytes,
	}
	if err := req.applyRestoreTests(policy); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}
	if req.StaleAfterHours != nil {
		policy.StaleAfterHours = *req.StaleAfterHours
	}

	if err := h.repo.CreateWithDestinations(r.Context(), policy, dests); err != nil {
		h.logger.Error("failed to create policy", zap.Error(err))
		ErrInternal(w)
		return
	}

	// Reload with destinations to return the full representation.
	full, destinations, err := h.repo.GetByIDWithDestinations(r.Context(), policy.ID)
	if err != nil {
		h.logger.Error("failed to reload policy after create", zap.Error(err))
		ErrInternal(w)
		return
	}

	// Register with scheduler if enabled.
	if policy.Enabled {
		if err := h.scheduler.AddPolicy(full); err != nil {
			// Non-fatal: the policy is persisted, scheduler can be resynced.
			h.logger.Error("failed to schedule policy after create",
				zap.String("policy_id", policy.ID.String()),
				zap.Error(err),
			)
		}
	}

	h.syncRestoreTests(full)

	agentName := ""
	if agent, err := h.agentRepo.GetByID(r.Context(), policy.AgentID); err == nil {
		agentName = agent.Name
	}
	logAudit(r, h.auditRepo, h.logger, "policy.create", "policy", policy.ID.String(), map[string]any{"name": policy.Name, "schedule": policy.Schedule, "enabled": policy.Enabled})
	Created(w, policyToResponse(full, destinations, agentName))
}

// syncRestoreTests makes the restore test scheduler follow a policy that was
// saved. Non-fatal, as for the backup scheduler.
func (h *PolicyHandler) syncRestoreTests(p *db.Policy) {
	if h.restoreTests == nil {
		return
	}
	if err := h.restoreTests.UpdatePolicy(p); err != nil {
		h.logger.Error("failed to sync the restore test scheduler",
			zap.String("policy_id", p.ID.String()),
			zap.Error(err),
		)
	}
}

// policyDestinations checks the destination entries of a create or update
// before anything is written (R-08, R-09): each must name an existing
// destination, not deleted, once. On a bad entry it writes the error response
// and reports false.
func (h *PolicyHandler) policyDestinations(w http.ResponseWriter, r *http.Request, entries []destinationEntryRequest) ([]db.PolicyDestination, bool) {
	dests := make([]db.PolicyDestination, 0, len(entries))
	seen := make(map[uuid.UUID]bool, len(entries))
	for _, d := range entries {
		destID, err := uuid.Parse(d.DestinationID)
		if err != nil {
			ErrBadRequest(w, "invalid destination_id: "+d.DestinationID)
			return nil, false
		}
		if seen[destID] {
			ErrBadRequest(w, "destination "+d.DestinationID+" is listed more than once")
			return nil, false
		}
		seen[destID] = true
		if _, err := h.destRepo.GetByID(r.Context(), destID); err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				ErrBadRequest(w, "destination "+d.DestinationID+" not found")
				return nil, false
			}
			h.logger.Error("failed to look up destination for policy", zap.String("destination_id", d.DestinationID), zap.Error(err))
			ErrInternal(w)
			return nil, false
		}
		dests = append(dests, db.PolicyDestination{DestinationID: destID, Priority: d.Priority})
	}
	return dests, true
}

// resolveDestinationPassword looks up the stored repository password on each
// given destination and returns it, provided every destination has one and
// they all agree — the policy's own password unlocks a repository shared by
// every destination it backs up to, so a mismatch here would silently create
// a policy that fails on its first run. The raw password never comes from the
// request body: it is read straight from the database record captured when
// the destination was imported.
func (h *PolicyHandler) resolveDestinationPassword(ctx context.Context, entries []destinationEntryRequest) (string, error) {
	var resolved string
	for _, d := range entries {
		destID, err := uuid.Parse(d.DestinationID)
		if err != nil {
			return "", fmt.Errorf("invalid destination_id %q", d.DestinationID)
		}
		dest, err := h.destRepo.GetByID(ctx, destID)
		if err != nil {
			return "", fmt.Errorf("destination %s not found", d.DestinationID)
		}
		if dest.RepoPassword == "" {
			return "", fmt.Errorf("destination %q has no stored repository password", dest.Name)
		}
		if resolved == "" {
			resolved = string(dest.RepoPassword)
		} else if resolved != string(dest.RepoPassword) {
			return "", errors.New("the selected destinations have different stored repository passwords")
		}
	}
	return resolved, nil
}

// GetByID handles GET /api/v1/policies/{id}.
// Returns the policy with its destination associations.
func (h *PolicyHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	policy, destinations, err := h.repo.GetByIDWithDestinations(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get policy", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	agentName := ""
	if agent, err := h.agentRepo.GetByID(r.Context(), policy.AgentID); err == nil {
		agentName = agent.Name
	}

	Ok(w, policyToResponse(policy, destinations, agentName).forReader(r))
}

// updatePolicyRequest is the JSON body for PATCH /api/v1/policies/{id}.
// All fields are optional — only non-nil values are applied.
// Destinations replaces the full set when non-empty; omitting it leaves destinations unchanged.
// RepoPassword is accepted only to refuse it with a clear message: the stored
// password is the key of the restic repository, and replacing it without
// changing the repository's key would break every backup.
type updatePolicyRequest struct {
	Name              *string                   `json:"name"`
	AgentID           *string                   `json:"agent_id"`
	Schedule          *string                   `json:"schedule"`
	Enabled           *bool                     `json:"enabled"`
	Sources           *string                   `json:"sources"`
	RepoPassword      *string                   `json:"repo_password"`
	HookPreBackup     *string                   `json:"hook_pre_backup"`
	HookPostBackup    *string                   `json:"hook_post_backup"`
	ExcludePatterns   *string                   `json:"exclude_patterns"`
	ExcludeCaches     *bool                     `json:"exclude_caches"`
	ExcludeIfPresent  *string                   `json:"exclude_if_present"`
	OneFileSystem     *bool                     `json:"one_file_system"`
	ResumeInterrupted *bool                     `json:"resume_interrupted"`
	NotifyOnSuccess   *string                   `json:"notify_on_success"`
	NotifyOnFailure   *string                   `json:"notify_on_failure"`
	HealthcheckURL    *string                   `json:"healthcheck_url"`
	LimitUploadKiB    *int                      `json:"limit_upload_kib"`
	LimitDownloadKiB  *int                      `json:"limit_download_kib"`
	StaleAfterHours   *int                      `json:"stale_after_hours"`
	Destinations      []destinationEntryRequest `json:"destinations"`
	restoreTestRequest
}

// Update handles PATCH /api/v1/policies/{id}.
// After persisting changes, syncs the scheduler to reflect the new schedule
// or enabled state.
func (h *PolicyHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	var req updatePolicyRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// Fetch current policy and its destinations.
	policy, destinations, err := h.repo.GetByIDWithDestinations(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get policy for update", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	watch := policyStaleWatch(policy)

	if req.Name != nil {
		if *req.Name == "" {
			ErrBadRequest(w, "name cannot be empty")
			return
		}
		policy.Name = *req.Name
	}
	if req.AgentID != nil {
		agentID, err := uuid.Parse(*req.AgentID)
		if err != nil {
			ErrBadRequest(w, "agent_id must be a valid UUID")
			return
		}
		if _, err := h.agentRepo.GetByID(r.Context(), agentID); err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				ErrBadRequest(w, "agent not found")
				return
			}
			h.logger.Error("failed to look up agent on policy update", zap.String("agent_id", agentID.String()), zap.Error(err))
			ErrInternal(w)
			return
		}
		policy.AgentID = agentID
	}
	if req.Schedule != nil {
		if *req.Schedule == "" {
			ErrBadRequest(w, "schedule cannot be empty")
			return
		}
		if err := validateSchedule(*req.Schedule); err != nil {
			ErrBadRequest(w, err.Error())
			return
		}
		policy.Schedule = *req.Schedule
	}
	if req.Enabled != nil {
		policy.Enabled = *req.Enabled
	}
	if req.Sources != nil {
		if err := validateSourcesJSON(*req.Sources); err != nil {
			ErrBadRequest(w, "sources: "+err.Error())
			return
		}
		// Command sources execute with agent privileges — only admins may
		// change them. Compared rather than merely detected, exactly like
		// the hook gates below, so a non-admin can still edit a policy's
		// schedule or retention without being blocked by a command source
		// they are leaving untouched.
		if commandSourcesChanged(policy.Sources, *req.Sources) && !isAdmin(r) {
			ErrForbidden(w)
			return
		}
		policy.Sources = *req.Sources
	}
	if req.RepoPassword != nil {
		ErrBadRequest(w, "repo_password cannot be changed after the policy is created")
		return
	}
	if req.HookPreBackup != nil {
		if err := validateHook(*req.HookPreBackup); err != nil {
			ErrBadRequest(w, "hook_pre_backup: "+err.Error())
			return
		}
		// Hook commands execute with agent privileges — only admins may change them.
		if *req.HookPreBackup != policy.HookPreBackup && !isAdmin(r) {
			ErrForbidden(w)
			return
		}
		policy.HookPreBackup = *req.HookPreBackup
	}
	if req.HookPostBackup != nil {
		if err := validateHook(*req.HookPostBackup); err != nil {
			ErrBadRequest(w, "hook_post_backup: "+err.Error())
			return
		}
		// Hook commands execute with agent privileges — only admins may change them.
		if *req.HookPostBackup != policy.HookPostBackup && !isAdmin(r) {
			ErrForbidden(w)
			return
		}
		policy.HookPostBackup = *req.HookPostBackup
	}
	if req.ResumeInterrupted != nil {
		policy.ResumeInterrupted = *req.ResumeInterrupted
	}
	if req.NotifyOnSuccess != nil {
		if err := validateNotifyOverride(*req.NotifyOnSuccess); err != nil {
			ErrBadRequest(w, "notify_on_success: "+err.Error())
			return
		}
		policy.NotifyOnSuccess = *req.NotifyOnSuccess
	}
	if req.NotifyOnFailure != nil {
		if err := validateNotifyOverride(*req.NotifyOnFailure); err != nil {
			ErrBadRequest(w, "notify_on_failure: "+err.Error())
			return
		}
		policy.NotifyOnFailure = *req.NotifyOnFailure
	}
	if req.HealthcheckURL != nil {
		if *req.HealthcheckURL != "" {
			if err := healthcheck.ValidateURL(*req.HealthcheckURL); err != nil {
				ErrBadRequest(w, err.Error())
				return
			}
		}
		// The server sends requests to the ping URL — only admins may change it.
		if *req.HealthcheckURL != policy.HealthcheckURL && !isAdmin(r) {
			ErrForbidden(w)
			return
		}
		policy.HealthcheckURL = *req.HealthcheckURL
	}
	if req.LimitUploadKiB != nil {
		if err := validateRateLimit(*req.LimitUploadKiB); err != nil {
			ErrBadRequest(w, "limit_upload_kib: "+err.Error())
			return
		}
		policy.LimitUploadKiB = *req.LimitUploadKiB
	}
	if req.LimitDownloadKiB != nil {
		if err := validateRateLimit(*req.LimitDownloadKiB); err != nil {
			ErrBadRequest(w, "limit_download_kib: "+err.Error())
			return
		}
		policy.LimitDownloadKiB = *req.LimitDownloadKiB
	}
	if req.ExcludePatterns != nil {
		policy.ExcludePatterns = normalizeJSONArray(*req.ExcludePatterns)
	}
	if req.ExcludeCaches != nil {
		policy.ExcludeCaches = *req.ExcludeCaches
	}
	if req.ExcludeIfPresent != nil {
		if err := validateExcludeIfPresent(*req.ExcludeIfPresent); err != nil {
			ErrBadRequest(w, "exclude_if_present: "+err.Error())
			return
		}
		policy.ExcludeIfPresent = normalizeJSONArray(*req.ExcludeIfPresent)
	}
	if req.OneFileSystem != nil {
		policy.OneFileSystem = *req.OneFileSystem
	}
	if req.StaleAfterHours != nil {
		if err := validateStaleAfterHours(*req.StaleAfterHours); err != nil {
			ErrBadRequest(w, "stale_after_hours: "+err.Error())
			return
		}
		policy.StaleAfterHours = *req.StaleAfterHours
	}

	// The server sends requests to the ping URL: only admins may change it.
	if u := req.restoreTestRequest.HealthcheckURL; u != nil && *u != policy.RestoreTestHealthcheckURL && !isAdmin(r) {
		ErrForbidden(w)
		return
	}
	if err := req.applyRestoreTests(policy); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}

	var dests []db.PolicyDestination // nil leaves the destinations unchanged
	if len(req.Destinations) > 0 {
		if dests, ok = h.policyDestinations(w, r, req.Destinations); !ok {
			return
		}
	}

	if policyStaleWatch(policy) != watch {
		policy.StaleWatchedFrom = new(time.Now().UTC())
	}

	if err := h.repo.UpdateWithDestinations(r.Context(), policy, dests); err != nil {
		h.logger.Error("failed to update policy", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}
	if dests != nil {
		destinations, err = h.repo.GetDestinations(r.Context(), id)
		if err != nil {
			h.logger.Error("failed to reload destinations after update", zap.String("id", id.String()), zap.Error(err))
			ErrInternal(w)
			return
		}
	}

	// Sync scheduler: handles enable/disable and schedule changes.
	if err := h.scheduler.UpdatePolicy(policy); err != nil {
		h.logger.Error("failed to sync scheduler after policy update",
			zap.String("policy_id", id.String()),
			zap.Error(err),
		)
	}

	h.syncRestoreTests(policy)

	logAudit(r, h.auditRepo, h.logger, "policy.update", "policy", id.String(), map[string]any{"name": policy.Name, "enabled": policy.Enabled})
	Ok(w, policyToResponse(policy, destinations, ""))
}

// Delete handles DELETE /api/v1/policies/{id}.
// Soft-deletes the policy and removes it from the scheduler.
func (h *PolicyHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	if err := h.repo.Delete(r.Context(), id); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to delete policy", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	if err := h.scheduler.RemovePolicy(id); err != nil {
		h.logger.Warn("failed to remove policy from scheduler",
			zap.String("policy_id", id.String()),
			zap.Error(err),
		)
	}

	if h.restoreTests != nil {
		h.restoreTests.RemovePolicy(id)
	}

	logAudit(r, h.auditRepo, h.logger, "policy.delete", "policy", id.String(), map[string]any{})
	NoContent(w)
}

// testHealthcheckRequest is the JSON body expected by
// POST /api/v1/policies/healthcheck/test.
type testHealthcheckRequest struct {
	URL string `json:"url"`
}

// TestHealthcheck handles POST /api/v1/policies/healthcheck/test (admin only).
// Sends a ping to the /log endpoint of the given check, so the policy form can
// verify a URL before saving it without changing the check's up/down state.
func (h *PolicyHandler) TestHealthcheck(w http.ResponseWriter, r *http.Request) {
	if h.pinger == nil {
		ErrServiceUnavailable(w, "healthcheck pings are not available")
		return
	}
	var req testHealthcheckRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := healthcheck.ValidateURL(req.URL); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}
	if err := h.pinger.Ping(r.Context(), req.URL, healthcheck.EventLog, "", "Test ping from Arkeep"); err != nil {
		ErrUnprocessable(w, err.Error())
		return
	}
	Ok(w, map[string]bool{"ok": true})
}

// Trigger handles POST /api/v1/policies/{id}/trigger.
// Manually triggers an immediate backup job for the policy, bypassing the
// cron schedule.
func (h *PolicyHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	job, err := h.scheduler.TriggerNow(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		if errors.Is(err, scheduler.ErrPolicyDisabled) {
			ErrConflict(w, "This policy is disabled. Enable it to run a backup.")
			return
		}
		if errors.Is(err, scheduler.ErrJobAlreadyQueued) {
			ErrConflict(w, "A backup for this policy is already queued and will start automatically.")
			return
		}
		h.logger.Error("failed to trigger policy",
			zap.String("policy_id", id.String()),
			zap.Error(err),
		)
		ErrInternal(w)
		return
	}

	logAudit(r, h.auditRepo, h.logger, "policy.trigger", "policy", id.String(), map[string]any{"job_id": job.ID.String()})
	Ok(w, map[string]string{"job_id": job.ID.String()})
}

// restoreTestTriggerResponse lists what became of each enabled destination of
// the policy: the job that tests it, or why there is none.
type restoreTestTriggerResponse struct {
	Jobs    []restoreTestTriggerJob     `json:"jobs"`
	Skipped []restoreTestTriggerSkipped `json:"skipped"`
}

type restoreTestTriggerJob struct {
	DestinationID   string `json:"destination_id"`
	DestinationName string `json:"destination_name"`
	JobID           string `json:"job_id"`
}

type restoreTestTriggerSkipped struct {
	DestinationID   string `json:"destination_id"`
	DestinationName string `json:"destination_name"`
	Reason          string `json:"reason"`
}

// TriggerRestoreTest handles POST /api/v1/policies/{id}/trigger-restore-test
// (admin only). It tests every enabled destination of the policy now,
// bypassing the schedule of the restore tests. It answers 409 when no test
// could be started.
func (h *PolicyHandler) TriggerRestoreTest(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	if h.restoreTests == nil {
		ErrServiceUnavailable(w, "restore tests are not available")
		return
	}

	results, err := h.restoreTests.TriggerNow(r.Context(), id)
	switch {
	case errors.Is(err, repositories.ErrNotFound):
		ErrNotFound(w)
		return
	case errors.Is(err, restoretestscheduler.ErrOff):
		ErrConflict(w, "Restore tests are off for this policy. Turn them on to run one.")
		return
	case err != nil:
		h.logger.Error("failed to trigger the restore tests", zap.String("policy_id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	resp := restoreTestTriggerResponse{Jobs: []restoreTestTriggerJob{}, Skipped: []restoreTestTriggerSkipped{}}
	jobIDs := []string{}
	reasons := []string{}
	for _, res := range results {
		if res.Err != nil {
			resp.Skipped = append(resp.Skipped, restoreTestTriggerSkipped{res.DestinationID.String(), res.DestinationName, res.Err.Error()})
			reasons = append(reasons, res.DestinationName+": "+res.Err.Error())
			continue
		}
		resp.Jobs = append(resp.Jobs, restoreTestTriggerJob{res.DestinationID.String(), res.DestinationName, res.Job.ID.String()})
		jobIDs = append(jobIDs, res.Job.ID.String())
	}
	if len(resp.Jobs) == 0 {
		ErrConflict(w, cmp.Or(strings.Join(reasons, "; "), "The policy has no enabled destination."))
		return
	}

	logAudit(r, h.auditRepo, h.logger, "policy.trigger_restore_test", "policy", id.String(), map[string]any{"job_ids": jobIDs})
	Ok(w, resp)
}

// -----------------------------------------------------------------------------
// Validation
// -----------------------------------------------------------------------------

// validateCreatePolicy checks required fields for policy creation and fills
// in the defaults of optional fields.
// minRepoPasswordLen is the minimum length, in characters, of a repository
// password typed for a policy. The GUI enforces the same value. A password
// resolved from a destination belongs to an existing repository and is not
// checked: it cannot be changed from here.
const minRepoPasswordLen = 8

// validateRepoPassword checks a repository password set on a policy.
func validateRepoPassword(password string) error {
	if utf8.RuneCountInString(password) < minRepoPasswordLen {
		return fmt.Errorf("repo_password must be at least %d characters", minRepoPasswordLen)
	}
	return nil
}

func validateCreatePolicy(req *createPolicyRequest) error {
	if req.Name == "" {
		return errors.New("name is required")
	}
	if req.AgentID == "" {
		return errors.New("agent_id is required")
	}
	if req.Schedule == "" {
		return errors.New("schedule is required")
	}
	if req.Sources == "" {
		return errors.New("sources is required")
	}
	if err := validateSourcesJSON(req.Sources); err != nil {
		return errors.New("sources: " + err.Error())
	}
	if !req.UseDestinationPassword {
		if req.RepoPassword == "" {
			return errors.New("repo_password is required")
		}
		if err := validateRepoPassword(req.RepoPassword); err != nil {
			return err
		}
	}
	if len(req.Destinations) == 0 && req.UseDestinationPassword {
		return errors.New("use_destination_password requires at least one destination")
	}
	if err := validateSchedule(req.Schedule); err != nil {
		return err
	}
	if err := validateHook(req.HookPreBackup); err != nil {
		return errors.New("hook_pre_backup: " + err.Error())
	}
	if err := validateHook(req.HookPostBackup); err != nil {
		return errors.New("hook_post_backup: " + err.Error())
	}
	if err := validateExcludeIfPresent(req.ExcludeIfPresent); err != nil {
		return errors.New("exclude_if_present: " + err.Error())
	}
	req.NotifyOnSuccess = cmp.Or(req.NotifyOnSuccess, db.NotifyInherit)
	if err := validateNotifyOverride(req.NotifyOnSuccess); err != nil {
		return errors.New("notify_on_success: " + err.Error())
	}
	req.NotifyOnFailure = cmp.Or(req.NotifyOnFailure, db.NotifyInherit)
	if err := validateNotifyOverride(req.NotifyOnFailure); err != nil {
		return errors.New("notify_on_failure: " + err.Error())
	}
	if req.HealthcheckURL != "" {
		if err := healthcheck.ValidateURL(req.HealthcheckURL); err != nil {
			return err
		}
	}
	if err := validateRateLimit(req.LimitUploadKiB); err != nil {
		return errors.New("limit_upload_kib: " + err.Error())
	}
	if err := validateRateLimit(req.LimitDownloadKiB); err != nil {
		return errors.New("limit_download_kib: " + err.Error())
	}
	if req.StaleAfterHours != nil {
		if err := validateStaleAfterHours(*req.StaleAfterHours); err != nil {
			return errors.New("stale_after_hours: " + err.Error())
		}
	}
	return nil
}

// maxRateLimitKiB is the largest transfer rate limit of a policy, in KiB/s
// (10 GiB/s), the bound the agent applies to its own default
// (restic.MaxLimitKiB). Mirrored in the GUI as MAX_RATE_LIMIT_KIB.
const maxRateLimitKiB = 10 * 1024 * 1024

// validateRateLimit checks a policy transfer rate limit in KiB/s: 0 (the
// agent's default) up to maxRateLimitKiB.
func validateRateLimit(kib int) error {
	if kib < 0 || kib > maxRateLimitKiB {
		return fmt.Errorf("must be between 0 (the agent's default) and %d KiB/s", maxRateLimitKiB)
	}
	return nil
}

// validateExcludeIfPresent checks the exclude_if_present field: empty, or a
// JSON array of "filename[:header]" entries as restic's --exclude-if-present
// takes them. restic fails the whole backup on an entry without a file name,
// so such an entry is refused here rather than on the first run.
func validateExcludeIfPresent(v string) error {
	if v == "" {
		return nil
	}
	var entries []string
	if err := json.Unmarshal([]byte(v), &entries); err != nil {
		return errors.New("must be a JSON array of strings")
	}
	for _, e := range entries {
		if strings.TrimSpace(e) == "" || strings.HasPrefix(e, ":") {
			return fmt.Errorf("entry %q has no file name", e)
		}
	}
	return nil
}

// validateNotifyOverride checks a per-policy notification override value.
func validateNotifyOverride(v string) error {
	switch v {
	case db.NotifyInherit, db.NotifyAlways, db.NotifyNever:
		return nil
	}
	return fmt.Errorf("must be one of %q, %q, %q", db.NotifyInherit, db.NotifyAlways, db.NotifyNever)
}

// validateSchedule parses a cron expression to ensure it's valid.
func validateSchedule(schedule string) error {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	if _, err := parser.Parse(schedule); err != nil {
		return errors.New("invalid schedule: " + err.Error())
	}
	return nil
}

// normalizeJSONArray returns s unchanged if non-empty, or "[]" as the default
// for optional JSON-array fields (e.g. exclude_patterns).
func normalizeJSONArray(s string) string {
	if s == "" {
		return "[]"
	}
	return s
}
