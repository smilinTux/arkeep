package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/unusual"
)

// unusualResponse is what makes a snapshot unusual, see internal/unusual.
type unusualResponse struct {
	*unusual.Finding
	// AcceptedAt is when an admin reviewed it, null until then.
	AcceptedAt *string `json:"accepted_at"`
}

func newUnusualResponse(s *db.Snapshot) *unusualResponse {
	f := unusual.Parse(s.Unusual)
	if f == nil {
		return nil
	}
	return &unusualResponse{Finding: f, AcceptedAt: rfc3339(s.UnusualAcceptedAt)}
}

// AcceptUnusual handles POST /api/v1/snapshots/{id}/unusual/accept (admin
// only). It marks the snapshot, and the unusual ones of the same policy before
// it, as reviewed: the alert clears, retention of the policy resumes, and the
// next backups are compared with this one. A snapshot with nothing to review
// changes nothing and is not audited.
func (h *SnapshotHandler) AcceptUnusual(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	snap, err := h.repo.GetByIDWithNames(ctx, id)
	if errors.Is(err, repositories.ErrNotFound) {
		ErrNotFound(w)
		return
	}
	if err != nil {
		h.logger.Error("failed to get snapshot", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}
	if snap.Unusual != "" && snap.UnusualAcceptedAt == nil {
		now := time.Now().UTC()
		n, err := h.repo.AcceptUnusual(ctx, &snap.Snapshot, now)
		if err != nil {
			h.logger.Error("failed to accept the unusual snapshot", zap.String("id", id.String()), zap.Error(err))
			ErrInternal(w)
			return
		}
		if n > 0 {
			logAudit(r, h.auditRepo, h.logger, "snapshot.unusual_accept", "snapshot", id.String(), map[string]any{
				"policy_name": snap.PolicyName, "restic_snapshot_id": snap.SnapshotID, "snapshots": n,
			})
		}
		snap.UnusualAcceptedAt = &now
	}
	Ok(w, snapshotWithNamesToResponse(*snap))
}

// defaultDiffBase is the snapshot target is compared with unless another is
// asked for: the one before it. The one before an unusual snapshot is often
// just as unusual, so that is compared with the last ordinary one, also after
// a review.
func (h *SnapshotHandler) defaultDiffBase(ctx context.Context, target *db.Snapshot) (*db.Snapshot, error) {
	if target.Unusual != "" {
		usual, err := h.repo.ListUsual(ctx, target, 50)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(usual, func(s db.Snapshot) bool { return s.Unusual == "" }); i >= 0 {
			return &usual[i], nil
		}
	}
	return h.repo.PreviousInSeries(ctx, target)
}
