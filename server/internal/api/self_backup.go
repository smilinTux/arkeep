package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// SelfBackupService is the part of selfbackup.Service the API uses.
type SelfBackupService interface {
	Status(ctx context.Context) (selfbackup.Status, error)
	Reload(ctx context.Context) error
	TriggerNow(ctx context.Context, requestedBy string) (*db.Job, error)
	EnsureKey(ctx context.Context) (selfbackup.Keyring, error)
	RotateKey(ctx context.Context) (selfbackup.Keyring, error)
	RetireKey(ctx context.Context, fingerprint string, force bool) (selfbackup.Keyring, error)
}

// SelfBackupHandler serves the server self-backup settings (ADR 0033).
type SelfBackupHandler struct {
	svc       SelfBackupService
	settings  repositories.SettingsRepository
	dests     repositories.DestinationRepository
	auditRepo repositories.AuditRepository
	logger    *zap.Logger
	now       func() time.Time
}

// NewSelfBackupHandler creates a SelfBackupHandler. svc may be nil in tests
// that do not exercise the self-backup: its routes then answer 503.
func NewSelfBackupHandler(svc SelfBackupService, settings repositories.SettingsRepository, dests repositories.DestinationRepository, auditRepo repositories.AuditRepository, logger *zap.Logger) *SelfBackupHandler {
	return &SelfBackupHandler{
		svc:       svc,
		settings:  settings,
		dests:     dests,
		auditRepo: auditRepo,
		logger:    logger.Named("self_backup_handler"),
		now:       time.Now,
	}
}

// Get handles GET /api/v1/settings/self-backup (admin only): the settings,
// the last outcome, the next run and whether the self-backup is overdue.
func (h *SelfBackupHandler) Get(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		ErrServiceUnavailable(w, "the server self-backup is not available")
		return
	}
	st, err := h.svc.Status(r.Context())
	if err != nil {
		h.logger.Error("failed to load self-backup status", zap.Error(err))
		ErrInternal(w)
		return
	}
	Ok(w, st)
}

// Update handles PUT /api/v1/settings/self-backup (admin only).
func (h *SelfBackupHandler) Update(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		ErrServiceUnavailable(w, "the server self-backup is not available")
		return
	}
	var req selfbackup.Settings
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}
	if req.DestinationID != nil {
		if _, err := h.dests.GetByID(r.Context(), *req.DestinationID); errors.Is(err, repositories.ErrNotFound) {
			ErrBadRequest(w, "destination not found")
			return
		} else if err != nil {
			h.logger.Error("failed to load self-backup destination", zap.Error(err))
			ErrInternal(w)
			return
		}
	}

	// The archive key exists from the moment the self-backup is enabled, so
	// a kit exported before the first run already opens it.
	if req.Enabled {
		if _, err := h.svc.EnsureKey(r.Context()); err != nil {
			h.logger.Error("failed to create the self-backup archive key", zap.Error(err))
			ErrInternal(w)
			return
		}
	}
	saved, err := selfbackup.SaveSettings(r.Context(), h.settings, req, h.now())
	if err != nil {
		h.logger.Error("failed to save self-backup settings", zap.Error(err))
		ErrInternal(w)
		return
	}
	if err := h.svc.Reload(r.Context()); err != nil {
		h.logger.Error("failed to reschedule the self-backup", zap.Error(err))
		ErrInternal(w)
		return
	}

	dest := ""
	if saved.DestinationID != nil {
		dest = saved.DestinationID.String()
	}
	logAudit(r, h.auditRepo, h.logger, "settings.self_backup.update", "settings", "", map[string]any{
		"enabled":        saved.Enabled,
		"destination_id": dest,
		"schedule":       saved.Schedule,
		"keep_last":      saved.KeepLast,
		"stream_timeout": saved.StreamTimeoutMinutes,
	})
	h.Get(w, r)
}

// Run handles POST /api/v1/settings/self-backup/run (admin only): start a
// self-backup now. 202 with {"data":{"job_id","status"}}, like every other
// run-now endpoint, or 409 when it cannot run.
func (h *SelfBackupHandler) Run(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		ErrServiceUnavailable(w, "the server self-backup is not available")
		return
	}
	email := ""
	if c := claimsFromCtx(r.Context()); c != nil {
		email = c.Email
	}
	job, err := h.svc.TriggerNow(r.Context(), email)
	if errors.Is(err, selfbackup.ErrNotReady) {
		ErrConflict(w, err.Error())
		return
	}
	if err != nil {
		h.logger.Error("failed to start the self-backup", zap.Error(err))
		ErrInternal(w)
		return
	}
	logAudit(r, h.auditRepo, h.logger, "self_backup.trigger", "job", job.ID.String(), map[string]any{})
	JSON(w, http.StatusAccepted, envelope{"data": map[string]string{"job_id": job.ID.String(), "status": job.Status}})
}

// RotateKey handles POST /api/v1/settings/self-backup/rotate-key (admin,
// session only): add an archive key that encrypts every archive from the
// next run on. Older keys stay, so a kit exported after this still opens
// every archive; the kit status turns stale until one is.
func (h *SelfBackupHandler) RotateKey(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		ErrServiceUnavailable(w, "the server self-backup is not available")
		return
	}
	keys, err := h.svc.RotateKey(r.Context())
	if errors.Is(err, selfbackup.ErrTooManyKeys) {
		ErrConflict(w, err.Error())
		return
	}
	if err != nil {
		h.logger.Error("failed to rotate the self-backup archive key", zap.Error(err))
		ErrInternal(w)
		return
	}
	pub := keys.Current().Recipient().String()
	logAudit(r, h.auditRepo, h.logger, "settings.self_backup.rotate_key", "settings", "", map[string]any{
		"public_key": pub,
		"keys":       len(keys),
	})
	Ok(w, map[string]any{"public_key": pub, "keys": len(keys)})
}

type retireKeyRequest struct {
	Fingerprint string `json:"fingerprint"`
	// Force retires the key although a destination that held self-backups
	// with it was deleted from Arkeep and cannot be checked.
	Force bool `json:"force"`
}

// RetireKey handles POST /api/v1/settings/self-backup/retire-key (admin,
// session only): remove an archive key, so kits exported from now on no
// longer carry it. Refused (409) for the newest key, while a self-backup runs,
// and while a repository still holds a snapshot encrypted to it: the message
// says which and what to forget first.
func (h *SelfBackupHandler) RetireKey(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil {
		ErrServiceUnavailable(w, "the server self-backup is not available")
		return
	}
	var req retireKeyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Fingerprint == "" {
		ErrBadRequest(w, "fingerprint is required")
		return
	}
	keys, err := h.svc.RetireKey(r.Context(), req.Fingerprint, req.Force)
	switch {
	case errors.Is(err, selfbackup.ErrKeyNotFound):
		ErrNotFound(w)
		return
	case errors.Is(err, selfbackup.ErrCurrentKey), errors.Is(err, selfbackup.ErrKeyInUse):
		ErrConflict(w, err.Error())
		return
	case err != nil:
		h.logger.Error("failed to retire a self-backup archive key", zap.Error(err))
		ErrInternal(w)
		return
	}
	logAudit(r, h.auditRepo, h.logger, "settings.self_backup.retire_key", "settings", "", map[string]any{
		"fingerprint": req.Fingerprint,
		"force":       req.Force,
		"keys":        len(keys),
	})
	Ok(w, map[string]any{"keys": len(keys)})
}
