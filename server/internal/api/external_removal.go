package api

import (
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// AcknowledgeExternalRemoval handles POST
// /api/v1/destinations/{id}/external-removal/acknowledge (admin only). It
// clears the alert raised when snapshots vanished from the destination's
// repository, or it shrank, outside Arkeep (see internal/vanished), which
// releases the retention sweeps held meanwhile. Acknowledging a destination
// without an alert changes nothing and is not audited.
func (h *DestinationHandler) AcknowledgeExternalRemoval(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	dest, err := h.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrNotFound(w)
			return
		}
		h.logger.Error("failed to get destination", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}

	since := dest.ExternalRemovalAt
	cleared, err := h.repo.SetExternalRemovalAt(ctx, id, nil)
	if err != nil {
		h.logger.Error("failed to acknowledge external removal", zap.String("id", id.String()), zap.Error(err))
		ErrInternal(w)
		return
	}
	if cleared {
		details := map[string]any{"name": dest.Name}
		if since != nil {
			details["alert_at"] = since.UTC().Format(time.RFC3339)
		}
		logAudit(r, h.auditRepo, h.logger, "destination.external_removal_acknowledge", "destination", id.String(), details)
	}
	dest.ExternalRemovalAt = nil

	resp := h.singleDestinationResponse(ctx, dest)
	if resp.Maintenance != nil {
		resp.Maintenance.By = requesterFor(r, resp.Maintenance.By)
	}
	Ok(w, resp)
}
