package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/shared/probe"
)

// Credential roles a destination probe can test: the credentials backups use,
// and those retention sweeps, integrity checks and repairs use.
const (
	probeRoleBackup      = "backup"
	probeRoleMaintenance = "maintenance"
)

// probeTarget returns the destination as a job of role gets it
// (destutil.ForRole, ADR 0030): the maintenance role probes the maintenance
// credentials when the destination has them, its own credentials otherwise.
func probeTarget(dest *db.Destination, role string) *db.Destination {
	if role == probeRoleMaintenance {
		return destutil.ForRole(dest, destutil.RoleMaintenance)
	}
	return destutil.ForRole(dest, destutil.RoleBackup)
}

// probePayload is the JSON body of a JOB_TYPE_PROBE_DESTINATION assignment:
// the destination as a job would reach it, without the repository password,
// which the probe never needs.
type probePayload struct {
	Type    string            `json:"type"`
	RepoURL string            `json:"repo_url"`
	Env     map[string]string `json:"env"`
}

// destinationProbeRecord is one stored probe: who ran it, when, and what it
// found. It is what destinations.probe_results holds per role, and what the
// API returns.
type destinationProbeRecord struct {
	AgentID   string       `json:"agent_id"`
	AgentName string       `json:"agent_name"`
	ProbedAt  string       `json:"probed_at"` // RFC 3339
	Result    probe.Result `json:"result"`
}

// decodeProbeResults reads destinations.probe_results. A missing or unreadable
// value gives an empty map: the probes are informative, never load-bearing.
func decodeProbeResults(raw string) map[string]destinationProbeRecord {
	out := map[string]destinationProbeRecord{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return map[string]destinationProbeRecord{}
		}
	}
	return out
}

// probeDestinationRequest is the body for POST /api/v1/destinations/{id}/probe.
type probeDestinationRequest struct {
	AgentID string `json:"agent_id"`
	// Role is the credential role to test, "backup" (the default) or
	// "maintenance".
	Role string `json:"role"`
}

// probeDestinationResponse is the stored probe of the requested role.
type probeDestinationResponse struct {
	Role string `json:"role"`
	destinationProbeRecord
}

// Probe handles POST /api/v1/destinations/{id}/probe. It asks the agent to
// test what the destination's credentials can do: list, read the repository
// config, write and delete a small object under probe.Dir, and on S3 read the
// bucket's versioning and default Object Lock retention. The result is stored
// as the destination's latest probe of that role and returned.
//
// It runs outside the destination's job locks: the probe never touches the
// repository's own files, so it can run beside a backup or a sweep.
func (h *DestinationHandler) Probe(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}

	var req probeDestinationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Role == "" {
		req.Role = probeRoleBackup
	}
	if req.Role != probeRoleBackup && req.Role != probeRoleMaintenance {
		ErrBadRequest(w, `role must be "backup" or "maintenance"`)
		return
	}
	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		ErrBadRequest(w, "agent_id is required and must be a valid UUID")
		return
	}

	ctx := r.Context()
	dest, err := h.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get destination for probe", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}
	agent, err := h.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrBadRequest(w, "agent not found")
			return
		}
		h.logger.Error("failed to get agent for probe", zap.String("agent_id", agentID.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	target := probeTarget(dest, req.Role)
	payloadBytes, err := json.Marshal(probePayload{
		Type:    target.Type,
		RepoURL: destutil.BuildRepoURL(target),
		Env:     destutil.BuildEnv(target),
	})
	if err != nil {
		h.logger.Error("failed to marshal probe payload", zap.Error(err))
		ErrInternal(w)
		return
	}

	// The agent bounds a probe to 90 seconds, past the server's default 30s
	// write timeout.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute)); err != nil {
		h.logger.Debug("probe: could not extend write deadline", zap.Error(err))
	}
	result, err := h.agentMgr.RequestDestinationProbe(ctx, agentID.String(), uuid.New().String(), payloadBytes)
	if err != nil {
		switch {
		case errors.Is(err, agentmanager.ErrAgentNotConnected):
			ErrConflict(w, "agent is not connected")
		case errors.Is(err, agentmanager.ErrDestinationProbeTimeout):
			ErrServiceUnavailable(w, "agent did not respond in time")
		default:
			h.logger.Error("destination probe request failed", zap.Error(err))
			ErrInternal(w)
		}
		return
	}
	if result.Err != "" {
		// The agent could not run the probe at all.
		if strings.Contains(result.Err, "unsupported job type") {
			ErrUnprocessable(w, "this agent is too old to test destinations: update it")
			return
		}
		ErrUnprocessable(w, "the agent could not run the probe: "+result.Err)
		return
	}
	var found probe.Result
	if err := json.Unmarshal(result.Result, &found); err != nil {
		h.logger.Warn("agent sent an unreadable probe result", zap.String("agent_id", agentID.String()), zap.Error(err))
		ErrUnprocessable(w, "the agent sent an unreadable probe result")
		return
	}
	found.Trim()

	record := destinationProbeRecord{
		AgentID:   agentID.String(),
		AgentName: agent.Name,
		ProbedAt:  time.Now().UTC().Format(time.RFC3339),
		Result:    found,
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		h.logger.Error("failed to marshal probe record", zap.Error(err))
		ErrInternal(w)
		return
	}
	if err := h.repo.SetProbeResult(ctx, id, req.Role, encoded); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to store probe result", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	logAudit(r, h.auditRepo, h.logger, "destination.probe", "destination", id.String(), map[string]any{
		"name":     dest.Name,
		"role":     req.Role,
		"agent_id": agentID.String(),
	})
	Ok(w, probeDestinationResponse{Role: req.Role, destinationProbeRecord: record})
}
