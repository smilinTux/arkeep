package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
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

// RecoveryKitTwoFactorCooloff is how long after two-factor authentication was
// turned off on an account that account cannot export the kit. Turning it off
// needs only the password (and an administrator can reset it), so without a
// wait a stolen password and session could remove the second factor and
// export at once. A day gives the owner time to notice the notification or
// the audit entry.
const RecoveryKitTwoFactorCooloff = 24 * time.Hour

// totpStepKeyPrefix, followed by the user ID, stores the last authenticator
// time step accepted for an export, so the same code cannot export twice.
const totpStepKeyPrefix = "recovery_kit.totp_last_step."

// forgetStep removes the step record of a deleted account.
func (h *RecoveryKitHandler) forgetStep(ctx context.Context, userID uuid.UUID) error {
	return h.src.Settings.Delete(ctx, totpStepKeyPrefix+userID.String())
}

// RecoveryKitHandler serves the break-glass recovery kit (ADR 0033). The kit
// holds every repository password and the server key, so the export is
// guarded more tightly than any other route: an admin, in an interactive
// session (never an API token), with a local account, who types their current
// password again.
type RecoveryKitHandler struct {
	src      recoverykit.Source
	users    repositories.UserRepository
	audit    repositories.AuditRepository
	store    RecoveryKitCommitter
	attempts *RateLimiter
	logger   *zap.Logger
	now      func() time.Time
	cooloff  time.Duration
	// stepMu serialises the check and the record of an accepted TOTP step.
	stepMu sync.Mutex
}

// RecoveryKitCommitter records an export together with its audit entry, in
// one transaction (recoverykit.Store).
type RecoveryKitCommitter interface {
	CommitExport(ctx context.Context, entry *db.AuditLog, rec recoverykit.Record) error
}

// NewRecoveryKitHandler creates a RecoveryKitHandler. With a nil store the
// export answers 503: it is never handed out unrecorded.
func NewRecoveryKitHandler(src recoverykit.Source, users repositories.UserRepository, audit repositories.AuditRepository, store RecoveryKitCommitter, logger *zap.Logger) *RecoveryKitHandler {
	return &RecoveryKitHandler{
		src:      src,
		users:    users,
		audit:    audit,
		store:    store,
		attempts: NewRateLimiter(recoveryKitAttempts, recoveryKitWindow),
		logger:   logger.Named("recovery_kit_handler"),
		now:      time.Now,
		cooloff:  RecoveryKitTwoFactorCooloff,
	}
}

// exportBlockedUntil is when the account may export again after two-factor
// authentication was turned off, nil when it may now.
func (h *RecoveryKitHandler) exportBlockedUntil(u *db.User) *time.Time {
	if u.TwoFactorDisabledAt == nil {
		return nil
	}
	until := u.TwoFactorDisabledAt.Add(h.cooloff).UTC()
	if !h.now().Before(until) {
		return nil
	}
	return &until
}

// consumeTOTP accepts code once: it must match the account's secret at a
// time step later than the last one accepted for an export.
func (h *RecoveryKitHandler) consumeTOTP(ctx context.Context, u *db.User, code string) (bool, error) {
	step, ok := auth.MatchTOTPStep(string(u.TOTPSecret), code, h.now())
	if !ok {
		return false, nil
	}
	h.stepMu.Lock()
	defer h.stepMu.Unlock()
	key := totpStepKeyPrefix + u.ID.String()
	row, err := h.src.Settings.Get(ctx, key)
	switch {
	case errors.Is(err, repositories.ErrNotFound):
	case err != nil:
		return false, err
	default:
		last, perr := strconv.ParseInt(string(row.Value), 10, 64)
		if perr == nil && step <= last {
			return false, nil
		}
	}
	if err := h.src.Settings.Set(ctx, key, db.EncryptedString(strconv.FormatInt(step, 10))); err != nil {
		return false, err
	}
	return true, nil
}

// Status handles GET /api/v1/settings/recovery-kit (admin, session only):
// when the last kit was exported, by whom, whether it is out of date, and
// whether the export form must ask the requesting admin for a 2FA code.
func (h *RecoveryKitHandler) Status(w http.ResponseWriter, r *http.Request) {
	st, err := recoverykit.LoadStatus(r.Context(), h.src)
	if err != nil {
		h.logger.Error("failed to load the recovery kit status", zap.Error(err))
		ErrInternal(w)
		return
	}
	if c := claimsFromCtx(r.Context()); c != nil {
		if id, err := parseUUIDString(c.UserID); err == nil {
			if u, err := h.users.GetByID(r.Context(), id); err == nil {
				st.SecondFactorRequired = u.TwoFactorEnabled
				st.ExportBlockedUntil = h.exportBlockedUntil(u)
			}
		}
	}
	Ok(w, st)
}

type exportRecoveryKitRequest struct {
	CurrentPassword string `json:"current_password"`
	// TOTPCode is the current authenticator code, required when the account
	// has two-factor authentication enabled.
	TOTPCode   string `json:"totp_code"`
	Passphrase string `json:"passphrase"`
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
		errJSON(w, http.StatusForbidden, "API tokens cannot make this request: it needs a session", "api_token_forbidden")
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
	// Turning two-factor off needs only the password: the export waits a
	// cooling-off period after it, whether it is back on by now or not.
	if until := h.exportBlockedUntil(user); until != nil {
		fail("two_factor_recently_disabled")
		errJSON(w, http.StatusForbidden, fmt.Sprintf("two-factor authentication was turned off on this account recently: the recovery kit can be exported again from %s", until.Format(time.RFC3339)), "two_factor_recently_disabled")
		return
	}
	// Checked before the code, so a weak passphrase does not use one up.
	if err := recoverykit.ValidatePassphrase(req.Passphrase); err != nil {
		ErrBadRequest(w, err.Error())
		return
	}
	// The password alone would let a phished password plus a stolen session
	// past the second factor the account asked for. Only an authenticator
	// code is accepted: recovery codes are for a lost device, not for this.
	// Each code exports at most once: a code seen over a shoulder or in a
	// proxy log cannot be replayed within its validity window.
	if user.TwoFactorEnabled {
		ok := false
		if req.TOTPCode != "" && totpCodePattern.MatchString(req.TOTPCode) {
			if ok, err = h.consumeTOTP(r.Context(), user, req.TOTPCode); err != nil {
				h.logger.Error("recovery kit: record the authentication code", zap.Error(err))
				ErrInternal(w)
				return
			}
		}
		if !ok {
			fail("wrong_second_factor")
			errJSON(w, http.StatusBadRequest, "authentication code is missing, incorrect or already used: wait for the next one", "second_factor_required")
			return
		}
	}

	if h.store == nil {
		ErrServiceUnavailable(w, "the recovery kit export is not available")
		return
	}
	file, name, rec, err := recoverykit.Export(r.Context(), h.src, user.Email, req.Passphrase, h.now())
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
	// The audit entry and the export record are written together, before a
	// single byte of the kit leaves: no audit, no record, no kit.
	if err := h.store.CommitExport(r.Context(), entry, rec); err != nil {
		h.logger.Error("recovery kit: audit or record write failed, kit withheld", zap.Error(err))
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
