package api

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// totpStepKeyPrefix, followed by a user ID, stores the last authenticator
// time step accepted from that account.
const totpStepKeyPrefix = "auth.totp_last_step."

// TOTPSteps accepts each authenticator code of an account once: a code is
// accepted only for a time step later than the last one accepted from the
// account, wherever it was typed (login, enrollment, turning two-factor off).
// A code seen over someone's shoulder, or read from a log, cannot be used
// again in the 90 seconds it stays valid.
type TOTPSteps struct {
	settings repositories.SettingsRepository
	now      func() time.Time
	// mu serialises the check and the record of a step: of two requests
	// with the same code, one wins.
	mu sync.Mutex
}

// NewTOTPSteps creates a TOTPSteps that records the steps in settings.
func NewTOTPSteps(settings repositories.SettingsRepository) *TOTPSteps {
	return &TOTPSteps{settings: settings, now: time.Now}
}

// stepStore is what a settings repository offers to write a step only if no
// one wrote one in between (repositories.gormSettingsRepository). With it the
// record holds across server processes sharing the database; without it (a
// test double) only within this process.
type stepStore interface {
	GetStored(ctx context.Context, key string) (*string, error)
	SwapIfUnchanged(ctx context.Context, key string, old *string, value db.EncryptedString) (bool, error)
}

// Consume reports whether code is a valid authenticator code for secret that
// was not accepted from the account before, and records its time step. An
// error means the record could not be read or written; the code must then be
// refused.
func (s *TOTPSteps) Consume(ctx context.Context, userID uuid.UUID, secret, code string) (bool, error) {
	step, ok := auth.MatchTOTPStep(secret, code, s.now())
	if !ok {
		return false, nil
	}
	if s.settings == nil {
		return false, errors.New("totp steps: no settings store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := totpStepKeyPrefix + userID.String()
	if cas, ok := s.settings.(stepStore); ok {
		return consumeStep(ctx, cas, key, step)
	}
	row, err := s.settings.Get(ctx, key)
	switch {
	case errors.Is(err, repositories.ErrNotFound):
	case err != nil:
		return false, err
	default:
		if last, perr := strconv.ParseInt(string(row.Value), 10, 64); perr == nil && step <= last {
			return false, nil
		}
	}
	if err := s.settings.Set(ctx, key, db.EncryptedString(strconv.FormatInt(step, 10))); err != nil {
		return false, err
	}
	return true, nil
}

// consumeStep records step for key if it is later than the recorded one, as
// a compare and set on the stored value: of two processes that read the same
// record, one writes and the other refuses the code.
func consumeStep(ctx context.Context, cas stepStore, key string, step int64) (bool, error) {
	stored, err := cas.GetStored(ctx, key)
	if err != nil {
		return false, err
	}
	if stored != nil {
		var last db.EncryptedString
		if err := last.Scan(*stored); err != nil {
			return false, err
		}
		if n, perr := strconv.ParseInt(string(last), 10, 64); perr == nil && step <= n {
			return false, nil
		}
	}
	return cas.SwapIfUnchanged(ctx, key, stored, db.EncryptedString(strconv.FormatInt(step, 10)))
}

// Forget removes the record of userID, when the account is deleted.
func (s *TOTPSteps) Forget(ctx context.Context, userID uuid.UUID) error {
	if s == nil || s.settings == nil {
		return nil
	}
	return s.settings.Delete(ctx, totpStepKeyPrefix+userID.String())
}
