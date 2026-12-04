package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/recoverykit"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// Per account, on top of the per address limit on the route: a stolen session
// gets few guesses at the password.
const (
	recoveryKitAttempts = 5
	recoveryKitWindow   = 15 * time.Minute
)

// RecoveryKitHandler serves the break-glass recovery kit (ADR 0033). The kit
// holds every repository password and the server key, so the export is
// guarded more tightly than any other route: an admin, in an interactive
// session (never an API token), with a local account, who types their current
// password again.
type RecoveryKitHandler struct {
	src      recoverykit.Source
	users    repositories.UserRepository
	audit    repositories.AuditRepository
	attempts *RateLimiter
	logger   *zap.Logger
	now      func() time.Time
}

// NewRecoveryKitHandler creates a RecoveryKitHandler.
func NewRecoveryKitHandler(src recoverykit.Source, users repositories.UserRepository, audit repositories.AuditRepository, logger *zap.Logger) *RecoveryKitHandler {
	return &RecoveryKitHandler{
		src:      src,
		users:    users,
		audit:    audit,
		attempts: NewRateLimiter(recoveryKitAttempts, recoveryKitWindow),
		logger:   logger.Named("recovery_kit_handler"),
		now:      time.Now,
	}
}

// RequireInteractiveSession refuses requests authenticated with an API token,
// whatever its method or scope. It must be used after Authenticate.
func RequireInteractiveSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if apiTokenFromCtx(r.Context()) != nil {
			errJSON(w, http.StatusForbidden, "this route needs an interactive session, not an API token", "api_token_forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Status handles GET /api/v1/settings/recovery-kit (admin, session only):
// when the last kit was exported, by whom, and whether it is out of date.
func (h *RecoveryKitHandler) Status(w http.ResponseWriter, r *http.Request) {
	st, err := recoverykit.LoadStatus(r.Context(), h.src)
	if err != nil {
		h.logger.Error("failed to load the recovery kit status", zap.Error(err))
		ErrInternal(w)
		return
	}
	Ok(w, st)
}

type exportRecoveryKitRequest struct {
	CurrentPassword string `json:"current_password"`
	Passphrase      string `json:"passphrase"`
}

// Export handles POST /api/v1/settings/recovery-kit (admin, session only).
// It answers with the encrypted kit as a download. Neither the passphrase nor
// the kit is ever logged or stored; the export itself is audited, and refused
// when the audit record cannot be written.
func (h *RecoveryKitHandler) Export(w http.ResponseWriter, r *http.Request) {
	claims := claimsFromCtx(r.Context())
	if claims == nil {
		ErrUnauthorized(w)
		return
	}
	// The route middleware already refuses tokens; checked again here because
	// this is the one route where a token must never get through.
	if apiTokenFromCtx(r.Context()) != nil {
		errJSON(w, http.StatusForbidden, "this route needs an interactive session, not an API token", "api_token_forbidden")
		return
	}
	userID, err := parseUUIDString(claims.UserID)
	if err != nil {
		ErrUnauthorized(w)
		return
	}
	if !h.attempts.Allow("recovery-kit:" + claims.UserID) {
		errJSON(w, http.StatusTooManyRequests, "too many attempts, try again later", "rate_limited")
		return
	}

	var req exportRecoveryKitRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			ErrUnauthorized(w)
			return
		}
		h.logger.Error("recovery kit: user lookup failed", zap.Error(err))
		ErrInternal(w)
		return
	}
	if !user.IsActive || user.Role != "admin" {
		ErrForbidden(w)
		return
	}
	fail := func(reason string) {
		logAuditDirect(r, h.audit, h.logger, user.ID, user.Email, "recovery_kit.export_failed", "settings", "recovery_kit", map[string]any{"reason": reason})
	}
	// An OIDC account has no password here to confirm, and Arkeep has no
	// step-up through the identity provider (ADR 0033).
	if user.OIDCProvider != "" {
		fail("oidc_account")
		errJSON(w, http.StatusForbidden, "the recovery kit can only be exported by a local admin account, which confirms its password", "local_account_required")
		return
	}
	// 400 rather than 401: the GUI reads 401 as an expired session.
	if !auth.VerifyPassword(req.CurrentPassword, string(user.Password)) {
		fail("wrong_password")
		ErrBadRequest(w, "current password is incorrect")
		return
	}
	if err := recoverykit.ValidatePassphrase(req.Passphrase); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}

	file, name, err := recoverykit.Export(r.Context(), h.src, user.Email, req.Passphrase, h.now())
	if err != nil {
		h.logger.Error("recovery kit: export failed", zap.Error(err))
		ErrInternal(w)
		return
	}
	entry := &db.AuditLog{
		UserID:       user.ID,
		UserEmail:    user.Email,
		Action:       "recovery_kit.export",
		ResourceType: "settings",
		ResourceID:   "recovery_kit",
		Details:      mustJSON(map[string]any{"file": name}),
		IPAddress:    clientIP(r),
	}
	if err := h.audit.Create(r.Context(), entry); err != nil {
		h.logger.Error("recovery kit: audit write failed, kit withheld", zap.Error(err))
		ErrInternal(w)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(file)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
