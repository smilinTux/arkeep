package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/retentionscheduler"
)

// maxPinNote caps the note of a pin, in characters.
const maxPinNote = 500

// pinResponse says who pinned a snapshot, when and why.
type pinResponse struct {
	At   string `json:"at"`
	By   string `json:"by"`
	Note string `json:"note"`
}

func newPinResponse(s *db.Snapshot) *pinResponse {
	if s.PinnedAt == nil {
		return nil
	}
	return &pinResponse{At: s.PinnedAt.UTC().Format(time.RFC3339), By: s.PinnedBy, Note: s.PinNote}
}

// pinRequest is the body of PUT /api/v1/snapshots/{id}/pin.
type pinRequest struct {
	Note string `json:"note"`
}

// Pin handles PUT /api/v1/snapshots/{id}/pin (admin only). Retention never
// forgets a pinned snapshot. On one that is pinned already it changes the note
// and nothing else.
func (h *SnapshotHandler) Pin(w http.ResponseWriter, r *http.Request) {
	snap, ok := h.loadForPin(w, r)
	if !ok {
		return
	}
	var req pinRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > maxPinNote {
		ErrBadRequest(w, fmt.Sprintf("the note can have at most %d characters", maxPinNote))
		return
	}
	if snap.DestinationDeleted {
		ErrConflict(w, "the destination of this snapshot was deleted: no retention runs on it")
		return
	}
	was := snap.Snapshot
	if snap.PinnedAt == nil {
		now := time.Now().UTC()
		snap.PinnedAt, snap.PinnedBy = &now, h.currentUserName(r)
	}
	snap.PinNote = note
	if !h.savePin(w, r, &snap.Snapshot) {
		return
	}
	if was.PinnedAt == nil {
		// Checked after the pin is saved: a sweep that starts from here on
		// reads it, and one that started before is found here (see
		// RetentionScheduler.dispatch).
		if msg, err := h.pinObstacle(r, snap.DestinationID); err != nil || msg != "" {
			if !h.savePin(w, r, &was) {
				return
			}
			if err != nil {
				h.logger.Error("failed to check the destination of a pin", zap.Error(err))
				ErrInternal(w)
				return
			}
			ErrConflict(w, msg)
			return
		}
	}
	logAudit(r, h.auditRepo, h.logger, "snapshot.pin", "snapshot", snap.ID.String(), map[string]any{
		"policy_name": snap.PolicyName, "restic_snapshot_id": snap.SnapshotID, "note": note,
	})
	Ok(w, snapshotWithNamesToResponse(*snap))
}

// Unpin handles DELETE /api/v1/snapshots/{id}/pin (admin only): the keep rules
// apply to the snapshot again.
func (h *SnapshotHandler) Unpin(w http.ResponseWriter, r *http.Request) {
	snap, ok := h.loadForPin(w, r)
	if !ok {
		return
	}
	if snap.PinnedAt != nil {
		note := snap.PinNote
		snap.PinnedAt, snap.PinnedBy, snap.PinNote = nil, "", ""
		if !h.savePin(w, r, &snap.Snapshot) {
			return
		}
		logAudit(r, h.auditRepo, h.logger, "snapshot.unpin", "snapshot", snap.ID.String(), map[string]any{
			"policy_name": snap.PolicyName, "restic_snapshot_id": snap.SnapshotID, "note": note,
		})
	}
	Ok(w, snapshotWithNamesToResponse(*snap))
}

func (h *SnapshotHandler) loadForPin(w http.ResponseWriter, r *http.Request) (*repositories.SnapshotWithNames, bool) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return nil, false
	}
	snap, err := h.repo.GetByIDWithNames(r.Context(), id)
	if errors.Is(err, repositories.ErrNotFound) {
		ErrNotFound(w)
		return nil, false
	}
	if err != nil {
		h.logger.Error("failed to get snapshot", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return nil, false
	}
	return snap, true
}

func (h *SnapshotHandler) savePin(w http.ResponseWriter, r *http.Request, s *db.Snapshot) bool {
	err := h.repo.SetPin(r.Context(), s.ID, s.PinnedAt, s.PinnedBy, s.PinNote)
	if errors.Is(err, repositories.ErrNotFound) {
		ErrNotFound(w)
		return false
	}
	if err != nil {
		h.logger.Error("failed to save the pin of a snapshot", zap.String("id", s.ID.String()), zap.Error(err))
		ErrInternal(w)
		return false
	}
	return true
}

// pinObstacle returns why a pin on the destination would not be honoured, ""
// when it is: the maintenance agent is too old, or a sweep that does not know
// the pin is on its way.
func (h *SnapshotHandler) pinObstacle(r *http.Request, destinationID uuid.UUID) (string, error) {
	ctx := r.Context()
	dest, err := h.dests.GetByID(ctx, destinationID)
	if err != nil {
		return "", err
	}
	if dest.RetentionAgentID != nil {
		_, err := retentionscheduler.PinnedSnapshots(ctx, h.dests, h.agents, dest.ID, *dest.RetentionAgentID)
		if errors.Is(err, retentionscheduler.ErrPinsUnsupported) {
			return err.Error(), nil
		}
		if err != nil && !errors.Is(err, repositories.ErrNotFound) {
			return "", err
		}
	}
	active, err := h.jobs.HasActiveJobOfType(ctx, "retention", dest.ID)
	if err != nil || !active {
		return "", err
	}
	return "a retention sweep of this destination is running or waiting: pin the snapshot when it has finished", nil
}

// currentUserName is the display name of who makes the request, or their email
// address when they have none.
func (h *SnapshotHandler) currentUserName(r *http.Request) string {
	claims := claimsFromCtx(r.Context())
	if claims == nil {
		return ""
	}
	if id, err := parseUUIDString(claims.UserID); err == nil {
		if user, err := h.users.GetByID(r.Context(), id); err == nil && user.DisplayName != "" {
			return user.DisplayName
		}
	}
	return claims.Email
}
