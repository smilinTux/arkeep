package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
)

// codeAt returns the TOTP code of secret at t.
func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, at)
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	return code
}

// TestTOTPSteps_AcceptEachCodeOnce checks the record itself: a code is
// accepted once, an older code after a newer one never, a later one is, and
// of parallel requests with the same code exactly one wins.
func TestTOTPSteps_AcceptEachCodeOnce(t *testing.T) {
	e := newTestEnv(t)
	secret := enable2FA(t, e.deps, createDBUser(t, e.deps, "u@test.local", "user"))
	user := uuid.New()
	now := time.Unix(1_800_000_015, 0)
	steps := NewTOTPSteps(e.deps.settings)
	steps.now = func() time.Time { return now }
	ctx := context.Background()

	consume := func(code string) bool {
		t.Helper()
		ok, err := steps.Consume(ctx, user, secret, code)
		if err != nil {
			t.Fatalf("Consume: %v", err)
		}
		return ok
	}
	cur, prev, next := codeAt(t, secret, now), codeAt(t, secret, now.Add(-30*time.Second)), codeAt(t, secret, now.Add(30*time.Second))
	if !consume(cur) {
		t.Fatal("a current code was refused")
	}
	if consume(cur) {
		t.Error("the same code was accepted twice")
	}
	if consume(prev) {
		t.Error("an older code was accepted after a newer one")
	}
	if consume("000000") && consume("12345") {
		t.Error("a wrong code was accepted")
	}
	if !consume(next) {
		t.Error("the next code was refused")
	}
	// Another account has its own record.
	if ok, err := steps.Consume(ctx, uuid.New(), secret, cur); err != nil || !ok {
		t.Errorf("another account: %v, %v; want accepted", ok, err)
	}

	// Parallel requests with one fresh code: one wins.
	later := now.Add(10 * time.Minute)
	steps.now = func() time.Time { return later }
	code := codeAt(t, secret, later)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if ok, err := steps.Consume(ctx, user, secret, code); err == nil && ok {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Errorf("%d parallel requests accepted one code, want 1", wins.Load())
	}
}

// TestTwoFactor_CodeUsedOnceAcrossRoutes checks that a code accepted at
// login cannot turn two-factor off (and the reverse needs a newer code), and
// that the code that enabled two-factor cannot sign in.
func TestTwoFactor_CodeUsedOnceAcrossRoutes(t *testing.T) {
	t.Run("a login code cannot turn two-factor off", func(t *testing.T) {
		e := newTestEnv(t)
		id := createDBUser(t, e.deps, "tfa@test.local", "user")
		secret := enable2FA(t, e.deps, id)
		code := currentCode(t, secret)

		out := loginStepOne(t, e, "tfa@test.local")
		assertStatus(t, e.post(t, "/api/v1/auth/login/2fa", "", map[string]string{"challenge_token": out.ChallengeToken, "code": code}), http.StatusOK)

		token := e.tokenForUser(t, id, "user")
		resp := e.post(t, "/api/v1/auth/2fa/disable", token, map[string]string{"password": "test-password-123", "code": code})
		assertStatus(t, resp, http.StatusBadRequest)
		// The next code does.
		next := codeAt(t, secret, time.Now().Add(30*time.Second))
		assertStatus(t, e.post(t, "/api/v1/auth/2fa/disable", token, map[string]string{"password": "test-password-123", "code": next}), http.StatusNoContent)
	})

	t.Run("the enrolling code cannot sign in", func(t *testing.T) {
		e := newTestEnv(t)
		id := createDBUser(t, e.deps, "tfa@test.local", "user")
		token := e.tokenForUser(t, id, "user")
		setupResp := e.post(t, "/api/v1/auth/2fa/setup", token, nil)
		var setup twoFactorSetup
		decodeData(t, setupResp, &setup)
		code := currentCode(t, setup.Secret)
		assertStatus(t, e.post(t, "/api/v1/auth/2fa/verify", token, map[string]string{"code": code}), http.StatusOK)

		out := loginStepOne(t, e, "tfa@test.local")
		assertStatus(t, e.post(t, "/api/v1/auth/login/2fa", "", map[string]string{"challenge_token": out.ChallengeToken, "code": code}), http.StatusBadRequest)
	})
}

// TestTwoFactorDisable_RateLimited checks that turning two-factor off is
// rate limited per client address like a login, and per account.
func TestTwoFactorDisable_RateLimited(t *testing.T) {
	t.Run("per address", func(t *testing.T) {
		e := newTestEnv(t)
		id := createDBUser(t, e.deps, "u@test.local", "user")
		enable2FA(t, e.deps, id)
		token := e.tokenForUser(t, id, "user")
		body := map[string]string{"password": "test-password-123", "code": "000000"}
		for i := 0; i < 5; i++ {
			assertStatus(t, e.post(t, "/api/v1/auth/2fa/disable", token, body), http.StatusBadRequest)
		}
		assertStatus(t, e.post(t, "/api/v1/auth/2fa/disable", token, body), http.StatusTooManyRequests)
	})

	t.Run("per account, from any address", func(t *testing.T) {
		e := newTestEnv(t)
		id := createDBUser(t, e.deps, "u@test.local", "user")
		secret := enable2FA(t, e.deps, id)
		token := e.tokenForUser(t, id, "user")
		body := map[string]string{"password": "test-password-123", "code": "000000"}
		for i := 0; i < maxTwoFactorAccountAttempts; i++ {
			assertStatus(t, postFromWithToken(t, e, fmt.Sprintf("198.51.100.%d:1234", i+1), "/api/v1/auth/2fa/disable", token, body), http.StatusBadRequest)
		}
		body["code"] = currentCode(t, secret)
		assertStatus(t, postFromWithToken(t, e, "203.0.113.1:1234", "/api/v1/auth/2fa/disable", token, body), http.StatusTooManyRequests)
	})
}

// postFromWithToken posts body to path as if from remote, with token.
func postFromWithToken(t *testing.T, e *testEnv, remote, path, token string, body any) *http.Response {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = remote
	w := httptest.NewRecorder()
	e.Config.Handler.ServeHTTP(w, req)
	return w.Result()
}

// TestTOTPSteps_OneWinnerAcrossProcesses: two servers sharing a database
// each have their own TOTPSteps (and lock); of parallel requests with one
// code, spread over both, still exactly one is accepted.
func TestTOTPSteps_OneWinnerAcrossProcesses(t *testing.T) {
	e := newTestEnv(t)
	secret := enable2FA(t, e.deps, createDBUser(t, e.deps, "p@test.local", "user"))
	user := uuid.New()
	now := time.Unix(1_800_000_015, 0)
	code := codeAt(t, secret, now)
	for round := range 5 {
		at := now.Add(time.Duration(round) * time.Minute)
		code = codeAt(t, secret, at)
		var wins atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			steps := NewTOTPSteps(e.deps.settings)
			steps.now = func() time.Time { return at }
			wg.Go(func() {
				if ok, err := steps.Consume(context.Background(), user, secret, code); err == nil && ok {
					wins.Add(1)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("round %d: %d of 8 processes accepted one code, want 1", round, wins.Load())
		}
	}
}

// TestTOTPSteps_ForgottenWhenTheUserIsDeleted: deleting an account removes
// its step record.
func TestTOTPSteps_ForgottenWhenTheUserIsDeleted(t *testing.T) {
	e := newTestEnv(t)
	id := createDBUser(t, e.deps, "gone@test.local", "user")
	secret := enable2FA(t, e.deps, id)
	if ok, err := NewTOTPSteps(e.deps.settings).Consume(context.Background(), id, secret, currentCode(t, secret)); err != nil || !ok {
		t.Fatalf("consume: %v, %v", ok, err)
	}
	if _, err := e.deps.settings.Get(context.Background(), totpStepKeyPrefix+id.String()); err != nil {
		t.Fatalf("no record after a code: %v", err)
	}
	resp := e.del(t, "/api/v1/users/"+id.String(), e.adminToken(t))
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := e.deps.settings.Get(context.Background(), totpStepKeyPrefix+id.String()); err == nil {
		t.Error("the step record outlived the account")
	}
}
