package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// SnapshotHandler groups all snapshot-related HTTP handlers.
// Snapshots are created automatically after each successful backup job and
// cached in the database. They are read-only except for deletion, which
// removes the cached record only — pruning the actual data from the backup
// engine is handled separately by the retention policy enforcement.
type SnapshotHandler struct {
	repo      repositories.SnapshotRepository
	dests     repositories.DestinationRepository
	agents    repositories.AgentRepository
	users     repositories.UserRepository
	policies  repositories.PolicyRepository
	jobs      repositories.JobRepository
	agentMgr  *agentmanager.Manager
	auditRepo repositories.AuditRepository
	logger    *zap.Logger
	// tickets holds the pending download tickets: see CreateDownload.
	tickets *downloadTickets
}

// NewSnapshotHandler creates a new SnapshotHandler.
func NewSnapshotHandler(
	repo repositories.SnapshotRepository,
	dests repositories.DestinationRepository,
	agents repositories.AgentRepository,
	users repositories.UserRepository,
	policies repositories.PolicyRepository,
	jobs repositories.JobRepository,
	agentMgr *agentmanager.Manager,
	auditRepo repositories.AuditRepository,
	logger *zap.Logger,
) *SnapshotHandler {
	return &SnapshotHandler{
		repo:      repo,
		dests:     dests,
		agents:    agents,
		users:     users,
		policies:  policies,
		jobs:      jobs,
		agentMgr:  agentMgr,
		auditRepo: auditRepo,
		logger:    logger.Named("snapshot_handler"),
		tickets:   newDownloadTickets(),
	}
}

// -----------------------------------------------------------------------------
// Request / Response types
// -----------------------------------------------------------------------------

// snapshotResponse is the JSON representation of a snapshot returned by the API.
type snapshotResponse struct {
	ID              string `json:"id"`
	PolicyID        string `json:"policy_id"`
	PolicyName      string `json:"policy_name"`
	DestinationID   string `json:"destination_id"`
	DestinationName string `json:"destination_name"`
	DestinationType string `json:"destination_type"`
	// DestinationDeleted is true when the snapshot's destination was deleted.
	// Its stored credentials are wiped on delete, so a restore needs them
	// supplied again and browse/download are unavailable.
	DestinationDeleted bool `json:"destination_deleted"`
	// RepoPasswordRequired is true when a restore must also supply the restic
	// repository password: the destination is deleted and no live policy holds
	// the password (the policy is gone, or the snapshot was imported).
	RepoPasswordRequired bool   `json:"repo_password_required"`
	AgentID              string `json:"agent_id"`
	AgentName            string `json:"agent_name"`
	JobID                string `json:"job_id"`
	ResticSnapshotID     string `json:"restic_snapshot_id"`
	SizeBytes            int64  `json:"size_bytes"`
	Tags                 string `json:"tags"`
	Hostname             string `json:"hostname"`
	IsImported           bool   `json:"is_imported"`
	CreatedAt            string `json:"created_at"`
	// Paths are the absolute paths the snapshot was taken of, in the form
	// restic stores them (see snapshotPaths), so the snapshot browser can open
	// at what was backed up instead of at the filesystem root.
	Paths []string `json:"paths"`
	// Summary is null when the restic summary of the snapshot is unknown (see
	// db.SnapshotSummary).
	Summary *snapshotSummaryResponse `json:"summary"`
	// Unusual says why the snapshot looks very different from the usual ones
	// of its policy; null when it does not.
	Unusual *unusualResponse `json:"unusual"`
	// Pin says who pinned the snapshot, when and why; null when it is not
	// pinned. Retention never forgets a pinned snapshot.
	Pin *pinResponse `json:"pin"`
}

// snapshotSummaryResponse is the restic summary of a snapshot. The size it
// added after compression is snapshotResponse.SizeBytes.
type snapshotSummaryResponse struct {
	BackupStart         string `json:"backup_start"`
	BackupEnd           string `json:"backup_end"`
	FilesNew            int64  `json:"files_new"`
	FilesChanged        int64  `json:"files_changed"`
	FilesUnmodified     int64  `json:"files_unmodified"`
	TotalFilesProcessed int64  `json:"total_files_processed"`
	TotalBytesProcessed int64  `json:"total_bytes_processed"`
	DataAdded           int64  `json:"data_added"`
}

// newSnapshotSummaryResponse returns nil when the summary of s is unknown.
func newSnapshotSummaryResponse(s *db.Snapshot) *snapshotSummaryResponse {
	if s.BackupStart == nil || s.BackupEnd == nil {
		return nil
	}
	return &snapshotSummaryResponse{
		BackupStart:         s.BackupStart.UTC().Format(time.RFC3339),
		BackupEnd:           s.BackupEnd.UTC().Format(time.RFC3339),
		FilesNew:            s.FilesNew,
		FilesChanged:        s.FilesChanged,
		FilesUnmodified:     s.FilesUnmodified,
		TotalFilesProcessed: s.FileCount,
		TotalBytesProcessed: s.TotalBytesProcessed,
		DataAdded:           s.DataAdded,
	}
}

// listSnapshotsResponse wraps a paginated list of snapshots.
type listSnapshotsResponse struct {
	Items []snapshotResponse `json:"items"`
	Total int64              `json:"total"`
}

// restoreRequest is the body for POST /api/v1/snapshots/{id}/restore.
type restoreRequest struct {
	AgentID      string   `json:"agent_id"`
	TargetPath   string   `json:"target_path"`
	IncludePaths []string `json:"include_paths,omitempty"`
	// Credentials and RepoPassword are only read when the snapshot's
	// destination was deleted (its stored secrets are wiped on delete). They
	// are used for this one restore and never persisted.
	Credentials  map[string]string `json:"credentials,omitempty"`
	RepoPassword string            `json:"repo_password,omitempty"`
	restoreOptions
}

// restoreOptions are the restic restore flags a restore may set. The zero
// value is restic's default: overwrite every existing file, delete nothing,
// verify nothing. Mirrors restic.RestoreOptions in the agent.
type restoreOptions struct {
	// Overwrite is restic's --overwrite mode: always, if-changed, if-newer or
	// never. Empty keeps restic's default (always).
	Overwrite string `json:"overwrite,omitempty"`
	// Delete removes files the snapshot does not hold from the restored
	// folders, so they match the snapshot exactly (--delete).
	Delete bool `json:"delete,omitempty"`
	// Verify reads every restored file back and checks it (--verify).
	Verify bool `json:"verify,omitempty"`
}

// restoreOverwriteModes are the values restoreOptions.Overwrite accepts.
var restoreOverwriteModes = []string{"always", "if-changed", "if-newer", "never"}

// validateRestoreOptions returns why the options cannot be used for a restore
// of includePaths to target, or "" when they can.
func validateRestoreOptions(o restoreOptions, target string, includePaths []string) string {
	if o.Overwrite != "" && !slices.Contains(restoreOverwriteModes, o.Overwrite) {
		return "overwrite must be one of always, if-changed, if-newer or never"
	}
	// In place, the restore target is the root of the machine: --delete
	// without a selection would remove everything the snapshot does not
	// hold. restic refuses it too.
	if o.Delete && target == "/" && len(includePaths) == 0 {
		return "an exact match restore to the original location needs the files or folders to restore: select them first"
	}
	return ""
}

// restoreJobParams is what a restore job records in db.Job.Params, shown on
// the job page. It holds no secret.
type restoreJobParams struct {
	TargetPath string `json:"target_path"`
	// Paths counts the selected files and folders, 0 for the whole snapshot.
	Paths int `json:"paths"`
	restoreOptions
}

// restoreResponse is returned after a restore job is successfully dispatched.
type restoreResponse struct {
	JobID string `json:"job_id"`
}

// restorePayload is the JSON-encoded payload embedded in a JobAssignment
// for JOB_TYPE_RESTORE jobs. Mirrors the struct in the agent executor.
type restorePayload struct {
	ResticSnapshotID string            `json:"restic_snapshot_id"`
	RepoPassword     string            `json:"repo_password"`
	TargetPath       string            `json:"target_path"`
	IncludePaths     []string          `json:"include_paths,omitempty"`
	Destination      destinationFields `json:"destination"`
	restoreOptions
}

// snapshotQueryPayload is the JSON-encoded payload for JOB_TYPE_SNAPSHOT_QUERY.
// Op names the question; the field of the same name carries its input.
// Mirrors snapshotQueryPayload in the agent's connection manager.
type snapshotQueryPayload struct {
	Op string `json:"op"`
	// RestorePreview is the restore to preview, for op "restore_preview".
	RestorePreview *restorePayload `json:"restore_preview,omitempty"`
	// FileVersions asks for one path in several snapshots, for op
	// "file_versions".
	FileVersions *fileVersionsPayload `json:"file_versions,omitempty"`
	// Diff compares two snapshots of one repository, for op "diff".
	Diff *snapshotDiffPayload `json:"diff,omitempty"`
}

// snapshotDiffPayload asks the agent what changed from the base snapshot to
// the target snapshot (restic diff).
type snapshotDiffPayload struct {
	RepoPassword string            `json:"repo_password"`
	Destination  destinationFields `json:"destination"`
	Base         string            `json:"base"`
	Target       string            `json:"target"`
}

// snapshotRef names one side of a diff.
type snapshotRef struct {
	ID               string `json:"id"`
	ResticSnapshotID string `json:"restic_snapshot_id"`
	CreatedAt        string `json:"created_at"`
}

func refOf(s *db.Snapshot) snapshotRef {
	return snapshotRef{ID: s.ID.String(), ResticSnapshotID: s.SnapshotID, CreatedAt: s.SnapshotAt.UTC().Format(time.RFC3339)}
}

// snapshotDiffResponse is what changed from Base to Target. Diff is the
// agent's answer: the changed files with their kind and sizes, the counts per
// kind, and restic's tally of files, folders and bytes added and removed.
type snapshotDiffResponse struct {
	Base   snapshotRef     `json:"base"`
	Target snapshotRef     `json:"target"`
	Diff   json.RawMessage `json:"diff"`
}

// fileVersionsPayload asks the agent for path in each of the snapshots of
// one repository (restic find).
type fileVersionsPayload struct {
	RepoPassword      string            `json:"repo_password"`
	Destination       destinationFields `json:"destination"`
	ResticSnapshotIDs []string          `json:"restic_snapshot_ids"`
	Path              string            `json:"path"`
}

// fileVersionsAnswer is the agent's answer to a file_versions query: the
// snapshots that hold the path, and the snapshot IDs the repository no
// longer has (a record not yet evicted by snapshot sync).
type fileVersionsAnswer struct {
	Versions []struct {
		Snapshot string `json:"snapshot"`
		Type     string `json:"type"`
		Size     int64  `json:"size"`
		Mtime    string `json:"mtime"`
	} `json:"versions"`
	Missing []string `json:"missing"`
}

// fileVersionsLimit caps the snapshots a file_versions query searches, the
// newest of the series.
const fileVersionsLimit = 100

// fileVersionResponse is one snapshot of a file's history. Present is false
// when the snapshot does not hold the path; the other file fields are then
// empty.
type fileVersionResponse struct {
	SnapshotID       string `json:"snapshot_id"`
	ResticSnapshotID string `json:"restic_snapshot_id"`
	CreatedAt        string `json:"created_at"`
	Present          bool   `json:"present"`
	Type             string `json:"type,omitempty"`
	Size             int64  `json:"size"`
	Mtime            string `json:"mtime,omitempty"`
}

// fileVersionsResponse is the history of one path: every snapshot searched,
// newest first, and how many snapshots the series holds in all.
type fileVersionsResponse struct {
	Path  string                `json:"path"`
	Items []fileVersionResponse `json:"items"`
	Total int64                 `json:"total"`
}

// snapshotRepoAccess is the part of the browse and download payloads that
// tells the agent how to open the snapshot's repository. Mirrors
// snapshotAccess in the agent's connection manager.
type snapshotRepoAccess struct {
	ResticSnapshotID string            `json:"restic_snapshot_id"`
	RepoPassword     string            `json:"repo_password"`
	Destination      destinationFields `json:"destination"`
}

// snapshotBrowsePayload is the JSON-encoded payload for JOB_TYPE_LIST_SNAPSHOT_FILES.
// Sent inline (not persisted) via the StreamJobs stream as a correlation request.
type snapshotBrowsePayload struct {
	snapshotRepoAccess
	Path string `json:"path"` // directory to list; empty means the snapshot root
}

// snapshotFileEntryResponse is a single file or directory within a snapshot.
type snapshotFileEntryResponse struct {
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Mtime string `json:"mtime"`
}

// snapshotBrowseResponse is the body returned by GET /api/v1/snapshots/{id}/browse.
type snapshotBrowseResponse struct {
	Entries []snapshotFileEntryResponse `json:"entries"`
}

// destinationFields carries the resolved details of the backup destination
// needed by the agent to authenticate against the restic repository.
type destinationFields struct {
	DestinationID string            `json:"destination_id"`
	Type          string            `json:"type"`
	RepoURL       string            `json:"repo_url"`
	Env           map[string]string `json:"env"`
}

// uuidString renders an optional UUID, returning "" when it is unset.
// Imported snapshots carry no policy and no job.
func uuidString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// snapshotWithNamesToResponse converts a SnapshotWithNames to a snapshotResponse.
func snapshotWithNamesToResponse(s repositories.SnapshotWithNames) snapshotResponse {
	policyID := uuidString(s.PolicyID)
	policyName := s.PolicyName
	jobID := uuidString(s.JobID)
	if s.IsImported {
		policyID = ""
		policyName = "(imported)"
		jobID = ""
	}
	return snapshotResponse{
		ID:                   s.ID.String(),
		PolicyID:             policyID,
		PolicyName:           policyName,
		DestinationID:        s.DestinationID.String(),
		DestinationName:      s.DestinationName,
		DestinationType:      s.DestinationType,
		DestinationDeleted:   s.DestinationDeleted,
		RepoPasswordRequired: s.DestinationDeleted && s.PolicyDeleted,
		AgentID:              s.AgentID,
		AgentName:            s.AgentName,
		JobID:                jobID,
		ResticSnapshotID:     s.SnapshotID,
		SizeBytes:            s.SizeBytes,
		Tags:                 s.Tags,
		Hostname:             s.Hostname,
		IsImported:           s.IsImported,
		CreatedAt:            s.SnapshotAt.UTC().Format(time.RFC3339),
		Paths:                snapshotPaths(s.Sources),
		Summary:              newSnapshotSummaryResponse(&s.Snapshot),
		Unusual:              newUnusualResponse(&s.Snapshot),
		Pin:                  newPinResponse(&s.Snapshot),
	}
}

// -----------------------------------------------------------------------------
// Handlers
// -----------------------------------------------------------------------------

// List handles GET /api/v1/snapshots.
func (h *SnapshotHandler) List(w http.ResponseWriter, r *http.Request) {
	opts := paginationOpts(r)

	filter, msg := parseSnapshotFilter(r)
	if msg != "" {
		ErrBadRequest(w, msg)
		return
	}
	snapshots, total, err := h.repo.ListFiltered(r.Context(), filter, opts)
	if err != nil {
		h.logger.Error("failed to list snapshots", zap.Error(err))
		ErrInternal(w)
		return
	}
	h.writeSnapshotList(w, snapshots, total)
}

// parseSnapshotFilter reads the snapshot list filters from the query string:
// policy_id (a UUID, or "none" for imported snapshots of no policy),
// destination_id and hostname (the host restic recorded or, for a snapshot
// a backup job recorded, the host of the policy's agent). It returns the
// message of a bad request when a parameter is invalid.
func parseSnapshotFilter(r *http.Request) (repositories.SnapshotFilter, string) {
	var filter repositories.SnapshotFilter
	q := r.URL.Query()
	if v := q.Get("policy_id"); v == "none" {
		filter.NoPolicy = true
	} else if v != "" {
		id, err := parseUUIDString(v)
		if err != nil {
			return filter, "invalid policy_id: must be a valid UUID or none"
		}
		filter.PolicyID = &id
	}
	if v := q.Get("destination_id"); v != "" {
		id, err := parseUUIDString(v)
		if err != nil {
			return filter, "invalid destination_id: must be a valid UUID"
		}
		filter.DestinationID = &id
	}
	if q.Has("hostname") {
		host := q.Get("hostname")
		filter.Hostname = &host
	}
	switch v := q.Get("pinned"); v {
	case "", "false":
	case "true":
		filter.Pinned = true
	default:
		return filter, "invalid pinned: must be true or false"
	}
	return filter, ""
}

// The timeline of the snapshot groups covers timeline_days days, 30 unless
// asked otherwise and never more than maxSnapshotTimelineDays.
const (
	defaultSnapshotTimelineDays = 30
	maxSnapshotTimelineDays     = 90
)

// snapshotGroupResponse is the snapshots of one policy on one host.
type snapshotGroupResponse struct {
	// PolicyID is null for imported snapshots of no policy.
	PolicyID      *string `json:"policy_id"`
	PolicyName    string  `json:"policy_name"`
	PolicyDeleted bool    `json:"policy_deleted"`
	Hostname      string  `json:"hostname"`
	Count         int64   `json:"count"`
	SizeBytes     int64   `json:"size_bytes"`
	FirstAt       string  `json:"first_at"`
	LastAt        string  `json:"last_at"`
	// Timeline counts the group's snapshots per day from timeline_from,
	// oldest first.
	Timeline []int64 `json:"timeline"`
}

type listSnapshotGroupsResponse struct {
	Items        []snapshotGroupResponse `json:"items"`
	TimelineFrom string                  `json:"timeline_from"`
	TimelineDays int                     `json:"timeline_days"`
}

// Groups handles GET /api/v1/snapshots/groups. It takes the filters of List
// and returns the matching snapshots grouped by policy and host: how many,
// what they added to their repositories, the first and last, and how many
// per day over timeline_days days from timeline_from (RFC 3339; by default
// the last 30 days up to now). A client passes its local midnight as
// timeline_from to get its own calendar days.
func (h *SnapshotHandler) Groups(w http.ResponseWriter, r *http.Request) {
	filter, msg := parseSnapshotFilter(r)
	if msg != "" {
		ErrBadRequest(w, msg)
		return
	}
	days := defaultSnapshotTimelineDays
	if v := r.URL.Query().Get("timeline_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxSnapshotTimelineDays {
			ErrBadRequest(w, fmt.Sprintf("invalid timeline_days: must be a whole number between 1 and %d", maxSnapshotTimelineDays))
			return
		}
		days = n
	}
	from := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	if v := r.URL.Query().Get("timeline_from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			ErrBadRequest(w, "invalid timeline_from: must be an RFC 3339 time")
			return
		}
		from = t
	}

	groups, err := h.repo.ListGroups(r.Context(), filter, from, days)
	if err != nil {
		h.logger.Error("failed to list snapshot groups", zap.Error(err))
		ErrInternal(w)
		return
	}
	items := make([]snapshotGroupResponse, len(groups))
	for i, g := range groups {
		item := snapshotGroupResponse{
			PolicyName:    g.PolicyName,
			PolicyDeleted: g.PolicyDeleted,
			Hostname:      g.Hostname,
			Count:         g.Count,
			SizeBytes:     g.SizeBytes,
			FirstAt:       g.FirstAt.UTC().Format(time.RFC3339),
			LastAt:        g.LastAt.UTC().Format(time.RFC3339),
			Timeline:      g.Timeline,
		}
		if g.PolicyID != nil {
			id := g.PolicyID.String()
			item.PolicyID = &id
		}
		items[i] = item
	}
	Ok(w, listSnapshotGroupsResponse{Items: items, TimelineFrom: from.UTC().Format(time.RFC3339), TimelineDays: days})
}

// GetByID handles GET /api/v1/snapshots/{id}.
func (h *SnapshotHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	snapshot, err := h.repo.GetByIDWithNames(r.Context(), id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get snapshot", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	Ok(w, snapshotWithNamesToResponse(*snapshot))
}

// Delete handles DELETE /api/v1/snapshots/{id}.
func (h *SnapshotHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	// The pin is part of the record: without it, the next sweep could forget
	// the snapshot.
	if snap, err := h.repo.GetByID(r.Context(), id); err == nil && snap.PinnedAt != nil {
		ErrConflict(w, "the snapshot is pinned: unpin it first")
		return
	}
	if err := h.repo.Delete(r.Context(), id); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to delete snapshot", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	logAudit(r, h.auditRepo, h.logger, "snapshot.delete", "snapshot", id.String(), map[string]any{})
	NoContent(w)
}

// Sentinel errors returned by resolveRepoAccess.
var (
	// errRepoPasswordUnavailable means the snapshot was imported and its
	// destination carries no stored repository password, so the repository
	// cannot be opened at all.
	errRepoPasswordUnavailable = errors.New("repository password unavailable")
	// errPolicyMissing means a snapshot produced by a backup no longer has the
	// policy it was created by.
	errPolicyMissing = errors.New("policy not found")
)

// resolveRepoAccess returns the Restic repository password needed to open the
// snapshot's repository and, when the snapshot belongs to a policy, that
// policy's agent.
//
// Snapshots produced by a backup take the password from their policy. Snapshots
// imported from a pre-existing repository have no policy: the password comes
// from the destination (stored at import time) and the returned agent is empty,
// so the caller must supply one.
func (h *SnapshotHandler) resolveRepoAccess(ctx context.Context, snapshot *db.Snapshot, dest *db.Destination) (repoPassword, policyAgentID string, err error) {
	if snapshot.PolicyID == nil {
		if dest.RepoPassword == "" {
			return "", "", errRepoPasswordUnavailable
		}
		return string(dest.RepoPassword), "", nil
	}

	policy, err := h.policies.GetByID(ctx, *snapshot.PolicyID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return "", "", errPolicyMissing
		}
		return "", "", err
	}
	return string(policy.RepoPassword), policy.AgentID.String(), nil
}

// writeRepoAccessError maps a resolveRepoAccess failure onto an HTTP response.
func (h *SnapshotHandler) writeRepoAccessError(w http.ResponseWriter, err error, action string) {
	switch {
	case errors.Is(err, errRepoPasswordUnavailable):
		ErrUnprocessable(w, "this snapshot was imported and its destination has no stored repository password — run the import again on the destination to store it")
	case errors.Is(err, errPolicyMissing):
		ErrBadRequest(w, "policy not found")
	default:
		h.logger.Error("failed to resolve repository access",
			zap.String("action", action),
			zap.Error(err),
		)
		ErrInternal(w)
	}
}

// applySuppliedCredentials prepares a deleted destination for a one-off
// restore: it rejects what such a restore cannot do and puts the
// caller-supplied credentials on the in-memory destination (never saved), so
// destutil builds the agent env exactly as for a live destination. It writes
// the error response and returns false on failure.
func applySuppliedCredentials(w http.ResponseWriter, dest *db.Destination, req *restoreRequest) bool {
	if len(req.IncludePaths) > 0 {
		ErrUnprocessable(w, "partial restore is not available for a snapshot whose destination was deleted — restore the whole snapshot instead")
		return false
	}
	if dest.Type == "s3" && (req.Credentials["access_key"] == "" || req.Credentials["secret_key"] == "") {
		ErrUnprocessable(w, "the destination of this snapshot was deleted and its credentials were erased — enter the access key and secret key to restore")
		return false
	}
	dest.Credentials = ""
	if len(req.Credentials) > 0 {
		creds, err := json.Marshal(req.Credentials)
		if err != nil {
			ErrBadRequest(w, "invalid credentials")
			return false
		}
		dest.Credentials = db.EncryptedString(creds)
	}
	return true
}

// failUndispatchedRestore closes a restore job that was created but never
// reached its agent, so it does not linger as pending.
func (h *SnapshotHandler) failUndispatchedRestore(ctx context.Context, jobID uuid.UUID, reason string) {
	now := time.Now()
	if err := h.jobs.UpdateStatus(ctx, jobID, "failed", nil, &now, reason); err != nil {
		h.logger.Warn("failed to mark undispatched restore job as failed",
			zap.String("job_id", jobID.String()),
			zap.Error(err),
		)
	}
}

// preparedRestore is a restore request that passed every check, with the
// payload the agent receives.
type preparedRestore struct {
	snapshotID  uuid.UUID
	snapshot    *db.Snapshot
	agentID     uuid.UUID
	destDeleted bool
	req         restoreRequest
	payload     restorePayload
}

// prepareRestore reads and checks a restore request, for Restore and
// PreviewRestore alike. It writes the error response and returns ok=false on
// failure.
//
// Flow:
//  1. Load snapshot → get restic_snapshot_id, destination_id, policy_id
//  2. Load destination → build repo URL and env (credentials). A deleted
//     destination's credentials were wiped: the caller supplies them, and the
//     restore must be full
//  3. Resolve repo password (from the policy, or the destination if imported;
//     for a deleted destination with neither, from the caller)
//  4. Require the chosen agent to be online — a restore is never queued
func (h *SnapshotHandler) prepareRestore(w http.ResponseWriter, r *http.Request) (*preparedRestore, bool) {
	snapshotID, ok := parseUUID(w, r, "id")
	if !ok {
		return nil, false
	}

	var req restoreRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrBadRequest(w, "invalid request body")
		return nil, false
	}
	if req.AgentID == "" {
		ErrBadRequest(w, "agent_id is required")
		return nil, false
	}
	if req.TargetPath == "" {
		ErrBadRequest(w, "target_path is required")
		return nil, false
	}

	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		ErrBadRequest(w, "invalid agent_id: must be a valid UUID")
		return nil, false
	}
	if msg := validateRestoreOptions(req.restoreOptions, req.TargetPath, req.IncludePaths); msg != "" {
		ErrBadRequest(w, msg)
		return nil, false
	}

	ctx := r.Context()

	// --- 1. Load snapshot ---
	snapshot, err := h.repo.GetByID(ctx, snapshotID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return nil, false
		}
		h.logger.Error("failed to load snapshot for restore", zap.Error(err))
		ErrInternal(w)
		return nil, false
	}

	// A folder restore recreates each path's full absolute path below the
	// target, so a target that is the original location of what is restored
	// (or a folder above it) nests a copy inside it and leaves the original
	// files as they were. Refuse it before anything is written.
	if msg, nested := nestedRestoreTarget(req.TargetPath, restoreSelection(req.IncludePaths, snapshot.Sources)); nested {
		ErrBadRequest(w, msg)
		return nil, false
	}

	// --- 2. Load destination ---
	// A deleted destination is still loaded: its type and config give the
	// repository address, and the caller supplies the wiped credentials.
	dest, err := h.dests.GetByIDIncludingDeleted(ctx, snapshot.DestinationID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrBadRequest(w, "destination not found")
			return nil, false
		}
		h.logger.Error("failed to load destination for restore", zap.Error(err))
		ErrInternal(w)
		return nil, false
	}
	destDeleted := dest.DeletedAt.Valid
	if destDeleted && !applySuppliedCredentials(w, dest, &req) {
		return nil, false
	}

	// --- 3. Resolve the repo password (from the policy, or from the
	// destination when the snapshot was imported). The agent stays the one the
	// caller asked for: a restore may legitimately target another machine.
	repoPassword, _, err := h.resolveRepoAccess(ctx, snapshot, dest)
	if err != nil {
		missing := errors.Is(err, errPolicyMissing) || errors.Is(err, errRepoPasswordUnavailable)
		if !destDeleted || !missing {
			h.writeRepoAccessError(w, err, "restore")
			return nil, false
		}
		if req.RepoPassword == "" {
			ErrUnprocessable(w, "the repository password is required: the destination of this snapshot was deleted and no policy holds the password any more")
			return nil, false
		}
		repoPassword = req.RepoPassword
	}

	// --- 4. Require an online agent ---
	// A restore is never queued for later: it writes to a path the user chose
	// now, and starting it hours later on reconnect would be a surprise (the
	// pending queue only rebuilds backups — see Scheduler.DispatchPending).
	if !h.agentMgr.IsConnected(agentID.String()) {
		ErrServiceUnavailable(w, "agent is not connected — start the restore again once the agent is online")
		return nil, false
	}

	return &preparedRestore{
		snapshotID:  snapshotID,
		snapshot:    snapshot,
		agentID:     agentID,
		destDeleted: destDeleted,
		req:         req,
		payload: restorePayload{
			ResticSnapshotID: snapshot.SnapshotID,
			RepoPassword:     repoPassword,
			TargetPath:       req.TargetPath,
			IncludePaths:     req.IncludePaths,
			Destination: destinationFields{
				DestinationID: dest.ID.String(),
				Type:          dest.Type,
				RepoURL:       destutil.BuildRepoURL(dest),
				Env:           destutil.BuildEnv(dest),
			},
			restoreOptions: req.restoreOptions,
		},
	}, true
}

// Restore handles POST /api/v1/snapshots/{id}/restore.
// Creates a restore job and dispatches it to the chosen agent via gRPC.
// The agent will run `restic restore <snapshot_id> --target <target_path>`,
// with --overwrite, --delete and --verify when the request sets them.
//
// After prepareRestore's checks it creates db.Job{Type: "restore"} for the
// chosen agent and dispatches a JobAssignment with JOB_TYPE_RESTORE; if
// dispatch still fails, the job is marked failed rather than left pending.
func (h *SnapshotHandler) Restore(w http.ResponseWriter, r *http.Request) {
	pr, ok := h.prepareRestore(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	req, snapshot, agentID := pr.req, pr.snapshot, pr.agentID

	// --- 5. Create restore job ---
	params, err := json.Marshal(restoreJobParams{TargetPath: req.TargetPath, Paths: len(req.IncludePaths), restoreOptions: req.restoreOptions})
	if err != nil {
		h.logger.Error("failed to marshal restore params", zap.Error(err))
		ErrInternal(w)
		return
	}
	job := &db.Job{
		PolicyID: snapshot.PolicyID,
		AgentID:  agentID,
		Type:     "restore",
		Status:   "pending",
		Params:   string(params),
	}
	if err := h.jobs.Create(ctx, job); err != nil {
		h.logger.Error("failed to create restore job", zap.Error(err))
		ErrInternal(w)
		return
	}

	// --- 6. Build and dispatch ---
	payloadBytes, err := json.Marshal(pr.payload)
	if err != nil {
		h.logger.Error("failed to marshal restore payload", zap.Error(err))
		h.failUndispatchedRestore(ctx, job.ID, "the restore could not be prepared")
		ErrInternal(w)
		return
	}

	assignment := &proto.JobAssignment{
		JobId:    job.ID.String(),
		PolicyId: uuidString(job.PolicyID),
		Type:     proto.JobType_JOB_TYPE_RESTORE,
		Payload:  payloadBytes,
	}

	if err := h.agentMgr.Dispatch(agentID.String(), assignment); err != nil {
		if errors.Is(err, agentmanager.ErrAgentNotConnected) {
			// The agent dropped between the online check and the dispatch.
			h.failUndispatchedRestore(ctx, job.ID, "the agent went offline before the restore could start — start it again once the agent is online")
			ErrServiceUnavailable(w, "agent is not connected — start the restore again once the agent is online")
			return
		}
		h.logger.Error("failed to dispatch restore job",
			zap.String("job_id", job.ID.String()),
			zap.String("agent_id", agentID.String()),
			zap.Error(err),
		)
		h.failUndispatchedRestore(ctx, job.ID, "the restore could not be sent to the agent")
		ErrInternal(w)
		return
	}

	h.logger.Info("restore job dispatched",
		zap.String("job_id", job.ID.String()),
		zap.String("snapshot_id", snapshot.SnapshotID),
		zap.String("agent_id", agentID.String()),
		zap.String("target_path", req.TargetPath),
	)

	logAudit(r, h.auditRepo, h.logger, "snapshot.restore", "snapshot", pr.snapshotID.String(), map[string]any{
		"snapshot_id":         snapshot.SnapshotID,
		"destination_id":      snapshot.DestinationID.String(),
		"destination_deleted": pr.destDeleted,
		"target_path":         req.TargetPath,
		"agent_id":            agentID.String(),
		"overwrite":           req.Overwrite,
		"delete":              req.Delete,
		"verify":              req.Verify,
	})
	Ok(w, restoreResponse{JobID: job.ID.String()})
}

// PreviewRestore handles POST /api/v1/snapshots/{id}/restore/preview. It takes
// the same body as Restore and runs the same checks, then asks the agent what
// the restore would do (restic restore --dry-run) and returns the agent's
// answer: counts and sizes per action ("restored", "updated", "unchanged",
// "deleted"), a sample of the files, and restic's summary. Nothing is
// written and no job is created.
func (h *SnapshotHandler) PreviewRestore(w http.ResponseWriter, r *http.Request) {
	pr, ok := h.prepareRestore(w, r)
	if !ok {
		return
	}

	result, ok := h.snapshotQuery(w, r, pr.agentID.String(), snapshotQueryPayload{Op: "restore_preview", RestorePreview: &pr.payload}, "restore preview")
	if !ok {
		return
	}
	Ok(w, json.RawMessage(result))
}

// FileVersions handles GET /api/v1/snapshots/{id}/versions?path=<path>[&agent_id=<id>].
// It returns path in each snapshot of the snapshot's series (its policy on its
// destination, see SnapshotRepository.ListSeries), newest first and at most
// fileVersionsLimit: present with its type, size and modification time, or
// absent. The agent answers with one restic find over all of them, which
// reads only the folders along the path.
func (h *SnapshotHandler) FileVersions(w http.ResponseWriter, r *http.Request) {
	snapshotID, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	path := r.URL.Query().Get("path")
	if !strings.HasPrefix(path, "/") || path == "/" {
		ErrBadRequest(w, "path must be the absolute path of a file or folder in the snapshot")
		return
	}

	access, agentID, ok := h.openSnapshot(w, r, snapshotID, r.URL.Query().Get("agent_id"), "versions")
	if !ok {
		return
	}
	snapshot, err := h.repo.GetByID(r.Context(), snapshotID)
	if err != nil {
		h.logger.Error("failed to load snapshot", zap.String("action", "versions"), zap.Error(err))
		ErrInternal(w)
		return
	}
	series, total, err := h.repo.ListSeries(r.Context(), snapshot, fileVersionsLimit)
	if err != nil {
		h.logger.Error("failed to list the snapshot series", zap.Error(err))
		ErrInternal(w)
		return
	}

	ids := make([]string, len(series))
	for i, s := range series {
		ids[i] = s.SnapshotID
	}
	result, ok := h.snapshotQuery(w, r, agentID, snapshotQueryPayload{Op: "file_versions", FileVersions: &fileVersionsPayload{
		RepoPassword:      access.RepoPassword,
		Destination:       access.Destination,
		ResticSnapshotIDs: ids,
		Path:              path,
	}}, "file versions")
	if !ok {
		return
	}
	var answer fileVersionsAnswer
	if err := json.Unmarshal(result, &answer); err != nil {
		errJSON(w, http.StatusBadGateway, "the agent returned an invalid answer", "agent_error")
		return
	}

	found := make(map[string]int, len(answer.Versions))
	for i, v := range answer.Versions {
		found[v.Snapshot] = i
	}
	items := make([]fileVersionResponse, 0, len(series))
	for _, s := range series {
		if slices.Contains(answer.Missing, s.SnapshotID) {
			total--
			continue
		}
		item := fileVersionResponse{
			SnapshotID:       s.ID.String(),
			ResticSnapshotID: s.SnapshotID,
			CreatedAt:        s.SnapshotAt.UTC().Format(time.RFC3339),
		}
		if i, ok := found[s.SnapshotID]; ok {
			v := answer.Versions[i]
			item.Present, item.Type, item.Size, item.Mtime = true, v.Type, v.Size, v.Mtime
		}
		items = append(items, item)
	}
	Ok(w, fileVersionsResponse{Path: path, Items: items, Total: total})
}

// Diff handles GET /api/v1/snapshots/{id}/diff[?base=<id>][&agent_id=<id>].
// It returns what changed from the base snapshot to this one: by default the
// snapshot taken just before it in its series (its policy on its
// destination, or the last usual one for an unusual snapshot), or any other
// snapshot of the same destination. The agent answers with restic diff, plus the sizes of the listed files.
func (h *SnapshotHandler) Diff(w http.ResponseWriter, r *http.Request) {
	snapshotID, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	var baseID uuid.UUID
	if b := r.URL.Query().Get("base"); b != "" {
		id, err := uuid.Parse(b)
		if err != nil {
			ErrBadRequest(w, "invalid base: must be a valid UUID")
			return
		}
		if id == snapshotID {
			ErrBadRequest(w, "pick two different snapshots to compare")
			return
		}
		baseID = id
	}

	access, agentID, ok := h.openSnapshot(w, r, snapshotID, r.URL.Query().Get("agent_id"), "diff")
	if !ok {
		return
	}
	target, err := h.repo.GetByID(r.Context(), snapshotID)
	if err != nil {
		h.logger.Error("failed to load snapshot", zap.String("action", "diff"), zap.Error(err))
		ErrInternal(w)
		return
	}

	var base *db.Snapshot
	if baseID != uuid.Nil {
		base, err = h.repo.GetByID(r.Context(), baseID)
		if errors.Is(err, repositories.ErrNotFound) {
			ErrBadRequest(w, "the base snapshot does not exist")
			return
		}
		if err == nil && base.DestinationID != target.DestinationID {
			ErrBadRequest(w, "both snapshots must be in the same destination")
			return
		}
	} else {
		base, err = h.defaultDiffBase(r.Context(), target)
		if errors.Is(err, repositories.ErrNotFound) {
			ErrUnprocessable(w, "this is the first snapshot of its policy on this destination: there is no earlier snapshot to compare it with")
			return
		}
	}
	if err != nil {
		h.logger.Error("failed to load the base snapshot", zap.Error(err))
		ErrInternal(w)
		return
	}

	result, ok := h.snapshotQuery(w, r, agentID, snapshotQueryPayload{Op: "diff", Diff: &snapshotDiffPayload{
		RepoPassword: access.RepoPassword,
		Destination:  access.Destination,
		Base:         base.SnapshotID,
		Target:       target.SnapshotID,
	}}, "snapshot diff")
	if !ok {
		return
	}
	Ok(w, snapshotDiffResponse{Base: refOf(base), Target: refOf(target), Diff: json.RawMessage(result)})
}

// snapshotQuery asks agentID the question in q (JOB_TYPE_SNAPSHOT_QUERY) and
// returns its JSON answer. On failure it writes the error response, naming
// the question as what, and reports ok=false.
func (h *SnapshotHandler) snapshotQuery(w http.ResponseWriter, r *http.Request, agentID string, q snapshotQueryPayload, what string) ([]byte, bool) {
	payloadBytes, err := json.Marshal(q)
	if err != nil {
		h.logger.Error("failed to marshal snapshot query", zap.String("op", q.Op), zap.Error(err))
		ErrInternal(w)
		return nil, false
	}

	// A query can read a large part of the repository, like a browse of a
	// cold repository: extend the write deadline past the agent wait.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Minute)); err != nil {
		h.logger.Debug("snapshot query: could not extend write deadline", zap.String("op", q.Op), zap.Error(err))
	}

	result, err := h.agentMgr.RequestSnapshotQuery(r.Context(), agentID, uuid.NewString(), payloadBytes)
	if err != nil {
		switch {
		case errors.Is(err, agentmanager.ErrAgentNotConnected):
			ErrServiceUnavailable(w, "agent is not connected")
		case errors.Is(err, agentmanager.ErrSnapshotBrowseTimeout):
			errJSON(w, http.StatusGatewayTimeout, what+" timed out", "gateway_timeout")
		default:
			h.logger.Error("snapshot query failed", zap.String("op", q.Op), zap.Error(err))
			ErrInternal(w)
		}
		return nil, false
	}
	if result.Err != "" {
		h.logger.Warn("agent reported error during snapshot query", zap.String("op", q.Op), zap.String("error", result.Err))
		errJSON(w, http.StatusBadGateway, result.Err, "agent_error")
		return nil, false
	}
	if !json.Valid(result.Result) {
		h.logger.Error("agent returned an invalid snapshot query answer", zap.String("op", q.Op))
		errJSON(w, http.StatusBadGateway, "the agent returned an invalid "+what, "agent_error")
		return nil, false
	}
	return result.Result, true
}

// Browse handles GET /api/v1/snapshots/{id}/browse[?path=<dir>][&agent_id=<id>].
// Returns the direct children of one directory within the snapshot by
// dispatching a JOB_TYPE_LIST_SNAPSHOT_FILES request to the agent chosen by
// openSnapshot via the existing StreamJobs stream (same pattern as
// JOB_TYPE_LIST_VOLUMES), blocking until the result or a timeout.
//
// The listing is non-recursive: the GUI expands one directory level at a time
// (lazy loading), so each response stays small and fast even on snapshots with
// millions of files. An empty path lists the snapshot root.
func (h *SnapshotHandler) Browse(w http.ResponseWriter, r *http.Request) {
	snapshotID, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	access, agentID, ok := h.openSnapshot(w, r, snapshotID, r.URL.Query().Get("agent_id"), "browse")
	if !ok {
		return
	}
	browsePayload := snapshotBrowsePayload{snapshotRepoAccess: access, Path: r.URL.Query().Get("path")}

	payloadBytes, err := json.Marshal(browsePayload)
	if err != nil {
		h.logger.Error("failed to marshal browse payload", zap.Error(err))
		ErrInternal(w)
		return
	}

	// Running restic ls against a cold remote repository (the first expansion
	// loads the index) can exceed the server's default 30s write timeout. Extend
	// the write deadline past the agent wait (snapshotBrowseTimeout, 5m) so the
	// response — success or the 504 — can always be written.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Minute)); err != nil {
		h.logger.Debug("browse: could not extend write deadline", zap.Error(err))
	}

	correlationID := uuid.NewString()
	result, err := h.agentMgr.RequestSnapshotBrowse(r.Context(), agentID, correlationID, payloadBytes)
	if err != nil {
		switch {
		case errors.Is(err, agentmanager.ErrAgentNotConnected):
			ErrServiceUnavailable(w, "agent is not connected")
		case errors.Is(err, agentmanager.ErrSnapshotBrowseTimeout):
			errJSON(w, http.StatusGatewayTimeout, "snapshot browse timed out", "gateway_timeout")
		default:
			h.logger.Error("snapshot browse failed", zap.Error(err))
			ErrInternal(w)
		}
		return
	}
	if result.Err != "" {
		h.logger.Warn("agent reported error during snapshot browse", zap.String("error", result.Err))
		errJSON(w, http.StatusBadGateway, result.Err, "agent_error")
		return
	}

	// --- 5. Map proto entries to response ---
	entries := make([]snapshotFileEntryResponse, len(result.Entries))
	for i, e := range result.Entries {
		entries[i] = snapshotFileEntryResponse{
			Path:  e.Path,
			Type:  e.Type,
			Size:  e.Size,
			Mtime: e.Mtime,
		}
	}
	Ok(w, snapshotBrowseResponse{Entries: entries})
}

// -----------------------------------------------------------------------------
// Internal helpers
// -----------------------------------------------------------------------------

// openSnapshot loads the snapshot and its destination, resolves the repository
// password, and picks the agent that runs restic against it: agentID when the
// caller chose one — any agent that can reach the repository will do, e.g.
// when the machine that took the snapshot is gone — else the snapshot's policy
// agent. It writes the error response and reports ok=false on failure.
func (h *SnapshotHandler) openSnapshot(w http.ResponseWriter, r *http.Request, snapshotID uuid.UUID, agentID, action string) (snapshotRepoAccess, string, bool) {
	ctx := r.Context()

	snapshot, err := h.repo.GetByID(ctx, snapshotID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return snapshotRepoAccess{}, "", false
		}
		h.logger.Error("failed to load snapshot", zap.String("action", action), zap.Error(err))
		ErrInternal(w)
		return snapshotRepoAccess{}, "", false
	}

	dest, err := h.dests.GetByIDIncludingDeleted(ctx, snapshot.DestinationID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrBadRequest(w, "destination not found")
			return snapshotRepoAccess{}, "", false
		}
		h.logger.Error("failed to load destination", zap.String("action", action), zap.Error(err))
		ErrInternal(w)
		return snapshotRepoAccess{}, "", false
	}
	if dest.DeletedAt.Valid {
		ErrUnprocessable(w, "the destination of this snapshot was deleted — browsing and downloading are not available, but you can still restore the whole snapshot by entering its credentials")
		return snapshotRepoAccess{}, "", false
	}

	repoPassword, policyAgentID, err := h.resolveRepoAccess(ctx, snapshot, dest)
	if err != nil {
		h.writeRepoAccessError(w, err, action)
		return snapshotRepoAccess{}, "", false
	}
	if agentID == "" {
		// An imported snapshot has no policy to name an agent: the caller must.
		agentID = policyAgentID
	}
	if _, err := uuid.Parse(agentID); err != nil {
		ErrBadRequest(w, "agent_id is required for an imported snapshot and must be a valid UUID")
		return snapshotRepoAccess{}, "", false
	}
	if !h.agentMgr.IsConnected(agentID) {
		ErrServiceUnavailable(w, "agent is not connected — ensure the agent is online and try again")
		return snapshotRepoAccess{}, "", false
	}

	return snapshotRepoAccess{
		ResticSnapshotID: snapshot.SnapshotID,
		RepoPassword:     repoPassword,
		Destination: destinationFields{
			DestinationID: dest.ID.String(),
			Type:          dest.Type,
			RepoURL:       destutil.BuildRepoURL(dest),
			Env:           destutil.BuildEnv(dest),
		},
	}, agentID, true
}

func (h *SnapshotHandler) writeSnapshotList(w http.ResponseWriter, snapshots []repositories.SnapshotWithNames, total int64) {
	items := make([]snapshotResponse, len(snapshots))
	for i := range snapshots {
		items[i] = snapshotWithNamesToResponse(snapshots[i])
	}
	Ok(w, listSnapshotsResponse{Items: items, Total: total})
}
