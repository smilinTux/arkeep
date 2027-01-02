package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/healthcheck"
	"github.com/arkeep-io/arkeep/server/internal/jobprogress"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
)

// JobHandler groups all job-related HTTP handlers.
type JobHandler struct {
	repo   repositories.JobRepository
	agents *agentmanager.Manager
	hub    *websocket.Hub
	pinger *healthcheck.Pinger // may be nil
	queue  QueueNotifier       // may be nil
	// progress holds the last progress of running jobs; may be nil.
	progress *jobprogress.Tracker
	logger   *zap.Logger
}

// QueueNotifier is told when a cancel may have freed a destination, so jobs
// waiting for it start promptly (issue #285). Satisfied by
// *destqueue.Dispatcher.
type QueueNotifier interface {
	Notify()
}

// NewJobHandler creates a new JobHandler.
func NewJobHandler(repo repositories.JobRepository, agents *agentmanager.Manager, hub *websocket.Hub, pinger *healthcheck.Pinger, queue QueueNotifier, logger *zap.Logger) *JobHandler {
	return &JobHandler{
		repo:   repo,
		agents: agents,
		hub:    hub,
		pinger: pinger,
		queue:  queue,
		logger: logger.Named("job_handler"),
	}
}

// -----------------------------------------------------------------------------
// Response types
// -----------------------------------------------------------------------------

// jobDestinationResponse represents the result of a job on a single destination.
type jobDestinationResponse struct {
	ID              string  `json:"id"`
	DestinationID   string  `json:"destination_id"`
	DestinationName string  `json:"destination_name"`
	Status          string  `json:"status"`
	SnapshotID      string  `json:"snapshot_id"`
	SizeBytes       int64   `json:"size_bytes"`
	StartedAt       *string `json:"started_at"`
	EndedAt         *string `json:"ended_at"`
	Error           string  `json:"error"`
	// RestoreTest is set for a restore test job that reported its result.
	RestoreTest *restoreTestResponse `json:"restore_test,omitempty"`
}

// restoreTestResponse is what a restore test (type "restore_test") found on a
// destination: its outcome (passed, skipped_size, skipped_disk or failed) and
// what it restored. The destination's error explains any outcome but passed.
type restoreTestResponse struct {
	Status string `json:"status"`
	Files  int64  `json:"files"`
	Bytes  int64  `json:"bytes"`
}

// jobDestinationCommandResponse represents the result of a single command
// source's own restic invocation (backup --stdin-from-command) to a single
// destination. A job/destination pair can have several of these — one per
// command source of the policy — distinct from the single regular backup
// result in jobDestinationResponse.
type jobDestinationCommandResponse struct {
	ID              string  `json:"id"`
	DestinationID   string  `json:"destination_id"`
	DestinationName string  `json:"destination_name"`
	SourceName      string  `json:"source_name"`
	Status          string  `json:"status"`
	SnapshotID      string  `json:"snapshot_id"`
	SizeBytes       int64   `json:"size_bytes"`
	StartedAt       *string `json:"started_at"`
	EndedAt         *string `json:"ended_at"`
	Error           string  `json:"error"`
}

// jobRetentionTagResponse represents the result of one restic tag's forget
// --prune sweep within a standalone retention job (type "retention"). A job
// can have several of these per destination — one per policy attached there,
// plus one per that policy's command sources.
type jobRetentionTagResponse struct {
	ID        string  `json:"id"`
	Tag       string  `json:"tag"`
	Status    string  `json:"status"`
	StartedAt *string `json:"started_at"`
	EndedAt   *string `json:"ended_at"`
	Error     string  `json:"error"`
}

// jobResponse is the JSON representation of a job.
type jobResponse struct {
	ID             string                          `json:"id"`
	PolicyID       string                          `json:"policy_id"`
	PolicyName     string                          `json:"policy_name"`
	AgentID        string                          `json:"agent_id"`
	AgentName      string                          `json:"agent_name"`
	Type           string                          `json:"type"`
	Status         string                          `json:"status"`
	Error          string                          `json:"error"`
	StartedAt      *string                         `json:"started_at"`
	EndedAt        *string                         `json:"ended_at"`
	Destinations   []jobDestinationResponse        `json:"destinations,omitempty"`
	CommandSources []jobDestinationCommandResponse `json:"command_sources,omitempty"`
	RetentionTags  []jobRetentionTagResponse       `json:"retention_tags,omitempty"`
	CreatedAt      string                          `json:"created_at"`
	// DestinationResults counts the job's results per destination (absent
	// for a job without destinations), and Partial is true for a failed job
	// that still succeeded on at least one destination. Both are derived
	// from the per-destination results; Status is unchanged.
	DestinationResults *destinationResultsResponse `json:"destination_results,omitempty"`
	Partial            bool                        `json:"partial"`
	// Params are the parameters of a job started from the GUI with options
	// (a repair's action and filters), null otherwise. RequestedBy is the
	// email of the admin who started it, "" for scheduled jobs.
	Params      json.RawMessage `json:"params"`
	RequestedBy string          `json:"requested_by"`
	// Progress is the last progress the agent reported for a running job,
	// absent otherwise (and until the first report after a server restart).
	Progress *jobprogress.Progress `json:"progress,omitempty"`
}

// destinationResultsResponse counts a job's results per destination.
type destinationResultsResponse struct {
	Total     int64 `json:"total"`
	Succeeded int64 `json:"succeeded"`
	Failed    int64 `json:"failed"`
}

// withDestinationResults sets the destination counts and the derived
// partial flag of a job response. A job without destinations keeps both
// unset.
func (resp *jobResponse) withDestinationResults(results repositories.DestinationResults) {
	if results.Total == 0 {
		return
	}
	resp.DestinationResults = &destinationResultsResponse{
		Total:     results.Total,
		Succeeded: results.Succeeded,
		Failed:    results.Failed,
	}
	resp.Partial = results.Partial(resp.Status)
}

// countDestinationResults counts the destination results of a job's
// destination rows, as CountDestinationResults does in SQL for a list.
func countDestinationResults(destinations []repositories.JobDestinationWithName) repositories.DestinationResults {
	results := repositories.DestinationResults{Total: int64(len(destinations))}
	for _, d := range destinations {
		switch d.Status {
		case "succeeded":
			results.Succeeded++
		case "failed":
			results.Failed++
		}
	}
	return results
}

// jobLogResponse represents a single log line from a job execution.
type jobLogResponse struct {
	ID        string `json:"id"`
	Level     string `json:"level"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// jobToResponse converts a JobWithNames and its associated slices to a
// jobResponse. destinations, commandSources and logs are passed separately
// because they are not embedded in the Job struct (see db/models.go for
// rationale). Pass nil for all three when building list responses where
// details are not needed.
func jobToResponse(j *repositories.JobWithNames, destinations []repositories.JobDestinationWithName, commandSources []repositories.JobDestinationCommandWithName, retentionTags []db.JobRetentionTag, logs []db.JobLog) jobResponse {
	resp := jobResponse{
		ID:             j.ID.String(),
		PolicyID:       uuidString(j.PolicyID),
		PolicyName:     j.PolicyName,
		AgentID:        j.AgentID.String(),
		AgentName:      j.AgentName,
		Type:           j.Type,
		Status:         j.Status,
		Error:          j.Error,
		Destinations:   make([]jobDestinationResponse, len(destinations)),
		CommandSources: make([]jobDestinationCommandResponse, len(commandSources)),
		RetentionTags:  make([]jobRetentionTagResponse, len(retentionTags)),
		CreatedAt:      j.CreatedAt.UTC().Format(time.RFC3339),
		RequestedBy:    j.RequestedBy,
	}
	if j.Params != "" && json.Valid([]byte(j.Params)) {
		resp.Params = json.RawMessage(j.Params)
	}

	if j.StartedAt != nil {
		s := j.StartedAt.UTC().Format(time.RFC3339)
		resp.StartedAt = &s
	}
	if j.EndedAt != nil {
		s := j.EndedAt.UTC().Format(time.RFC3339)
		resp.EndedAt = &s
	}

	for i, jd := range destinations {
		d := jobDestinationResponse{
			ID:              jd.ID.String(),
			DestinationID:   jd.DestinationID.String(),
			DestinationName: jd.DestinationName,
			Status:          jd.Status,
			SnapshotID:      jd.SnapshotID,
			SizeBytes:       jd.SizeBytes,
			Error:           jd.Error,
		}
		if jd.RestoreTestStatus != "" {
			d.RestoreTest = &restoreTestResponse{Status: jd.RestoreTestStatus, Files: jd.RestoreTestFiles, Bytes: jd.RestoreTestBytes}
		}
		if jd.StartedAt != nil {
			s := jd.StartedAt.UTC().Format(time.RFC3339)
			d.StartedAt = &s
		}
		if jd.EndedAt != nil {
			s := jd.EndedAt.UTC().Format(time.RFC3339)
			d.EndedAt = &s
		}
		resp.Destinations[i] = d
	}

	for i, jc := range commandSources {
		c := jobDestinationCommandResponse{
			ID:              jc.ID.String(),
			DestinationID:   jc.DestinationID.String(),
			DestinationName: jc.DestinationName,
			SourceName:      jc.SourceName,
			Status:          jc.Status,
			SnapshotID:      jc.SnapshotID,
			SizeBytes:       jc.SizeBytes,
			Error:           jc.Error,
		}
		if jc.StartedAt != nil {
			s := jc.StartedAt.UTC().Format(time.RFC3339)
			c.StartedAt = &s
		}
		if jc.EndedAt != nil {
			s := jc.EndedAt.UTC().Format(time.RFC3339)
			c.EndedAt = &s
		}
		resp.CommandSources[i] = c
	}

	for i, rt := range retentionTags {
		t := jobRetentionTagResponse{
			ID:     rt.ID.String(),
			Tag:    rt.Tag,
			Status: rt.Status,
			Error:  rt.Error,
		}
		if rt.StartedAt != nil {
			s := rt.StartedAt.UTC().Format(time.RFC3339)
			t.StartedAt = &s
		}
		if rt.EndedAt != nil {
			s := rt.EndedAt.UTC().Format(time.RFC3339)
			t.EndedAt = &s
		}
		resp.RetentionTags[i] = t
	}

	// logs is unused in the job response body — served separately via
	// GET /jobs/{id}/logs. Accepted here to keep the call sites uniform.
	_ = logs

	return resp
}

// listJobsResponse wraps a paginated list of jobs.
type listJobsResponse struct {
	Items []jobResponse `json:"items"`
	Total int64         `json:"total"`
}

// -----------------------------------------------------------------------------
// Handlers
// -----------------------------------------------------------------------------

// List handles GET /api/v1/jobs.
// Supports optional filtering by policy_id, agent_id, destination_id, status,
// type, a creation time range (from inclusive, to exclusive, RFC 3339) and
// day (a UTC date) via query parameters; filters combine with AND.
// Destinations are not included in list responses — use GET /jobs/{id} for details.
func (h *JobHandler) List(w http.ResponseWriter, r *http.Request) {
	opts := paginationOpts(r)

	filter, msg := parseJobFilter(r)
	if msg != "" {
		ErrBadRequest(w, msg)
		return
	}

	jobs, total, err := h.repo.ListFiltered(r.Context(), filter, opts)
	if err != nil {
		h.logger.Error("failed to list jobs", zap.Error(err))
		ErrInternal(w)
		return
	}
	h.writeJobList(w, r, jobs, total)
}

// jobCountsResponse counts the jobs of a filter by status and by type.
type jobCountsResponse struct {
	Status map[string]int64 `json:"status"`
	Type   map[string]int64 `json:"type"`
}

// Counts handles GET /api/v1/jobs/counts. It takes the filters of List and
// counts the matching jobs by status and by type, each count leaving out
// its own filter: the status counts say how many jobs each status would
// list with the other filters kept.
func (h *JobHandler) Counts(w http.ResponseWriter, r *http.Request) {
	filter, msg := parseJobFilter(r)
	if msg != "" {
		ErrBadRequest(w, msg)
		return
	}
	counts, err := h.repo.CountFacets(r.Context(), filter)
	if err != nil {
		h.logger.Error("failed to count jobs", zap.Error(err))
		ErrInternal(w)
		return
	}
	Ok(w, jobCountsResponse{Status: counts.Status, Type: counts.Type})
}

// parseJobFilter reads the job list filters from the query string. It
// returns the message of a bad request when a parameter is invalid.
func parseJobFilter(r *http.Request) (repositories.JobFilter, string) {
	var filter repositories.JobFilter
	// Server self-backup jobs exist only for an admin session: left out of
	// both the list and its counts for anyone else.
	if !seesServerBackupJobs(r) {
		filter.ExcludeTypes = []string{selfbackup.JobType}
	}
	q := r.URL.Query()
	for _, f := range []struct {
		param string
		dst   **uuid.UUID
	}{
		{"policy_id", &filter.PolicyID},
		{"agent_id", &filter.AgentID},
		{"destination_id", &filter.DestinationID},
	} {
		v := q.Get(f.param)
		if v == "" {
			continue
		}
		id, err := parseUUIDString(v)
		if err != nil {
			return filter, "invalid " + f.param + ": must be a valid UUID"
		}
		*f.dst = &id
	}

	if status := q.Get("status"); status != "" {
		switch status {
		case "pending", "waiting", "running", "succeeded", "failed", "cancelled", "interrupted":
			filter.Status = status
		default:
			return filter, "invalid status: must be one of pending, waiting, running, succeeded, failed, cancelled, interrupted"
		}
	}

	if jobType := q.Get("type"); jobType != "" {
		switch jobType {
		case "backup", "restore", "retention", "check", "repair", "prune", db.JobTypeRestoreTest:
			filter.Type = jobType
		default:
			return filter, "invalid type: must be one of backup, restore, retention, check, repair, prune, restore_test"
		}
	}

	for _, f := range []struct {
		param string
		dst   **time.Time
	}{
		{"from", &filter.CreatedFrom},
		{"to", &filter.CreatedBefore},
	} {
		v := q.Get(f.param)
		if v == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return filter, "invalid " + f.param + ": must be an RFC 3339 time"
		}
		*f.dst = &at
	}
	if filter.CreatedFrom != nil && filter.CreatedBefore != nil && !filter.CreatedFrom.Before(*filter.CreatedBefore) {
		return filter, "invalid range: from must be before to"
	}

	// day=YYYY-MM-DD: jobs created on that UTC day, as the backup calendar
	// counts them.
	if raw := q.Get("day"); raw != "" {
		day, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return filter, "invalid day: must be a date as YYYY-MM-DD"
		}
		filter.Day = &day
	}

	return filter, ""
}

// GetByID handles GET /api/v1/jobs/{id}.
// Returns the job (with policy and agent names) and its destinations.
// Logs are served separately via GET /api/v1/jobs/{id}/logs to keep this
// response compact.
func (h *JobHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	if h.hidesServerBackupJob(w, r, id) {
		return
	}

	job, destinations, commandSources, retentionTags, logs, err := h.repo.GetByIDWithDetails(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get job", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	resp := jobToResponse(job, destinations, commandSources, retentionTags, logs)
	resp.withDestinationResults(countDestinationResults(destinations))
	resp.RequestedBy = requesterFor(r, resp.RequestedBy)
	h.addProgress(&resp)
	Ok(w, resp)
}

// GetLogs handles GET /api/v1/jobs/{id}/logs.
// Returns all log lines for the job ordered by timestamp ascending.
func (h *JobHandler) GetLogs(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	if h.hidesServerBackupJob(w, r, id) {
		return
	}

	logs, err := h.repo.GetLogs(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get job logs", zap.String("job_id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	items := make([]jobLogResponse, len(logs))
	for i, l := range logs {
		items[i] = jobLogResponse{
			ID:        l.ID.String(),
			Level:     l.Level,
			Message:   l.Message,
			Timestamp: l.Timestamp.UTC().Format(time.RFC3339),
		}
	}

	Ok(w, items)
}

// hidesServerBackupJob answers 404 to a caller who may not see server backup
// jobs when job id is one, or does not exist, and reports whether it answered.
// It reads the job alone, so neither details nor logs of a hidden job are
// loaded.
func (h *JobHandler) hidesServerBackupJob(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	if seesServerBackupJobs(r) {
		return false
	}
	job, err := h.repo.GetByID(r.Context(), id)
	if errors.Is(err, repositories.ErrNotFound) || (err == nil && job.Type == selfbackup.JobType) {
		ErrNotFound(w)
		return true
	}
	if err != nil {
		h.logger.Error("failed to get job", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return true
	}
	return false
}

// ListByPolicy handles GET /api/v1/policies/{id}/jobs.
// Returns a paginated list of jobs for a specific policy.
func (h *JobHandler) ListByPolicy(w http.ResponseWriter, r *http.Request) {
	policyID, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	opts := paginationOpts(r)

	jobs, total, err := h.repo.ListByPolicy(r.Context(), policyID, opts)
	if err != nil {
		h.logger.Error("failed to list jobs by policy",
			zap.String("policy_id", policyID.String()),
			zap.Error(err),
		)
		ErrInternal(w)
		return
	}

	h.writeJobList(w, r, jobs, total)
}

// -----------------------------------------------------------------------------
// Internal helpers
// -----------------------------------------------------------------------------

// seesServerBackupJobs reports whether the request may read or cancel server
// self-backup jobs: only an admin's interactive session, like every other
// part of the self-backup (ADR 0100). For anyone else those jobs do not
// exist: their logs describe the server's own archive, and cancelling one
// would stop the server's backup.
func seesServerBackupJobs(r *http.Request) bool {
	if apiTokenFromCtx(r.Context()) != nil {
		return false
	}
	claims := claimsFromCtx(r.Context())
	return claims != nil && claims.Role == "admin"
}

// writeJobList converts a slice of JobWithNames to a listJobsResponse and writes it.
// Destinations are not included in list responses — only in single-job detail.
// Each item carries its destination counts and partial flag, read for the
// whole page in one query.
func (h *JobHandler) writeJobList(w http.ResponseWriter, r *http.Request, jobs []repositories.JobWithNames, total int64) {
	ids := make([]uuid.UUID, len(jobs))
	for i := range jobs {
		ids[i] = jobs[i].ID
	}
	results, err := h.repo.CountDestinationResults(r.Context(), ids)
	if err != nil {
		h.logger.Error("failed to count job destination results", zap.Error(err))
		ErrInternal(w)
		return
	}

	items := make([]jobResponse, len(jobs))
	for i := range jobs {
		items[i] = jobToResponse(&jobs[i], nil, nil, nil, nil)
		items[i].withDestinationResults(results[jobs[i].ID])
		items[i].RequestedBy = requesterFor(r, items[i].RequestedBy)
		h.addProgress(&items[i])
	}
	Ok(w, listJobsResponse{Items: items, Total: total})
}

// addProgress adds the last progress reported for a running job to resp.
func (h *JobHandler) addProgress(resp *jobResponse) {
	if resp.Status != "running" {
		return
	}
	if p, ok := h.progress.Get(resp.ID); ok {
		resp.Progress = &p
	}
}

// Cancel handles POST /api/v1/jobs/{id}/cancel.
// Marks the job as cancelled in the database and sends a cancel signal to the
// agent of a running job, or of a pending job when the agent is connected.
// Jobs waiting for a busy destination were never sent to an agent and are
// cancelled immediately without agent involvement.
func (h *JobHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	job, err := h.repo.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get job for cancellation", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}
	if job.Type == selfbackup.JobType && !seesServerBackupJobs(r) {
		ErrNotFound(w)
		return
	}

	if job.Status != "pending" && job.Status != "waiting" && job.Status != "running" {
		ErrConflict(w, "job is already in a terminal state")
		return
	}

	now := time.Now().UTC()
	if err := h.repo.UpdateStatus(r.Context(), id, "cancelled", job.StartedAt, &now, ""); err != nil {
		// The job reached a terminal state between the read above and this write.
		if errors.Is(err, repositories.ErrTerminalState) {
			ErrConflict(w, "job is already in a terminal state")
			return
		}
		h.logger.Error("failed to cancel job", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	// Notify the agent to abort a running job, or to drop a pending one: a
	// pending job may already sit in the agent's local queue, behind the job it
	// is running, and would start there once its turn came, after the cancel
	// released its destinations to other jobs. The agent reports
	// JOB_STATUS_CANCELLED, which the already-cancelled DB row now refuses.
	// A waiting job was never sent to an agent.
	switch {
	case job.Status == "running":
		if err := h.agents.SendCancel(job.AgentID.String(), id.String()); err != nil {
			// Non-fatal: the DB is already updated; the agent will detect shutdown
			// or orphan recovery will handle it.
			h.logger.Warn("could not send cancel signal to agent",
				zap.String("job_id", id.String()),
				zap.String("agent_id", job.AgentID.String()),
				zap.Error(err),
			)
		}
	case job.Status == "pending" && h.agents.IsConnected(job.AgentID.String()):
		// An offline agent gets its pending jobs again when it reconnects,
		// and a cancelled job is no longer among them.
		if err := h.agents.SendCancel(job.AgentID.String(), id.String()); err != nil {
			h.logger.Warn("could not send cancel signal for a pending job to agent",
				zap.String("job_id", id.String()),
				zap.String("agent_id", job.AgentID.String()),
				zap.Error(err),
			)
		}
	}

	// The cancel released the job's busy gates: jobs queued behind them can go.
	if h.queue != nil {
		h.queue.Notify()
	}

	// Publish a WebSocket event so all open job-detail pages update immediately.
	h.hub.Publish("job:"+id.String(), websocket.Message{
		Type: websocket.MsgJobStatus,
		Payload: map[string]any{
			"job_id":      id.String(),
			"status":      "cancelled",
			"finished_at": now.Format(time.RFC3339),
		},
	})

	// The agent's own CANCELLED report is refused as terminal, so this is the
	// only place a user-cancelled backup pings its Healthchecks check.
	if h.pinger != nil {
		go h.pinger.ReportJob(context.WithoutCancel(r.Context()), id, "cancelled", "cancelled by user")
	}

	Ok(w, map[string]string{"status": "cancelled"})
}

// parseUUIDString parses a raw UUID string, returning an error if invalid.
// Used for query parameter parsing where parseUUID (path param) is not applicable.
func parseUUIDString(s string) (uuid.UUID, error) {
	return uuid.Parse(s)
}
