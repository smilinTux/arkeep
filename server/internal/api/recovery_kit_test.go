package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/recoverykit"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

const (
	kitTestPassphrase = "correct horse battery staple"
	kitTestRepoPass   = "test-repo-password-for-kit"
	kitTestCredential = "TEST-SECRET-ACCESS-KEY-not-real"
)

func seedKitDestination(t *testing.T, e *testEnv) {
	t.Helper()
	d := &db.Destination{
		Name: "kit-dest", Type: "s3", Enabled: true,
		Config:       `{"endpoint":"s3.example.com","bucket":"example-bucket"}`,
		Credentials:  db.EncryptedString(`{"access_key":"TEST-ACCESS-KEY-not-real","secret_key":"` + kitTestCredential + `"}`),
		RepoPassword: db.EncryptedString(kitTestRepoPass),
	}
	if err := e.deps.dests.Create(context.Background(), d); err != nil {
		t.Fatal(err)
	}
}

func kitAudit(t *testing.T, e *testEnv, action string) []db.AuditLog {
	t.Helper()
	entries, _, err := e.deps.audit.List(context.Background(), repositories.AuditFilter{Action: action}, repositories.ListOptions{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []db.AuditLog
	for _, a := range entries {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

func exportKit(t *testing.T, e *testEnv, token, password, passphrase string) *http.Response {
	t.Helper()
	return e.post(t, "/api/v1/settings/recovery-kit", token, map[string]string{
		"current_password": password,
		"passphrase":       passphrase,
	})
}

func TestRecoveryKit_ExportAndStatus(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	session := e.tokenForUser(t, adminID, "admin")

	var st recoverykit.Status
	resp := e.get(t, "/api/v1/settings/recovery-kit", session)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &st)
	if st.Generated {
		t.Fatalf("status before any export = %+v", st)
	}

	resp = exportKit(t, e, session, "test-password-123", kitTestPassphrase)
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="arkeep-recovery-kit-`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	file, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(file), kitTestRepoPass) {
		t.Fatal("the repository password is readable in the downloaded file")
	}
	doc, err := recoverykit.Decrypt(file, kitTestPassphrase)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !strings.Contains(string(doc), kitTestRepoPass) || !strings.Contains(string(doc), "kit-dest") {
		t.Error("the kit lacks the destination or its password")
	}
	if strings.Contains(string(doc), kitTestCredential) {
		t.Error("the kit contains a storage credential")
	}

	if got := kitAudit(t, e, "recovery_kit.export"); len(got) != 1 || got[0].UserID != adminID {
		t.Errorf("export audit = %+v", got)
	} else if strings.Contains(got[0].Details, kitTestPassphrase) {
		t.Error("the passphrase is in the audit record")
	}

	resp = e.get(t, "/api/v1/settings/recovery-kit", session)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &st)
	if !st.Generated || st.Stale || st.GeneratedBy != "kit-admin@test.local" {
		t.Errorf("status after export = %+v", st)
	}
}

// TestRecoveryKit_Refused covers every way the export must fail, and checks
// that none of them hands out a kit or records an export.
func TestRecoveryKit_Refused(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	userID := createDBUser(t, e.deps, "kit-user@test.local", "user")
	session := e.tokenForUser(t, adminID, "admin")

	// An admin's API token. Tokens are read-only today; the kit routes refuse
	// them by name so a future write scope cannot reach them either.
	plain, hash, hint, err := auth.GenerateAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.deps.apiTokens.Create(context.Background(), &db.APIToken{
		UserID: adminID, Name: "automation", TokenHash: hash, Hint: hint, Scope: "read",
	}); err != nil {
		t.Fatal(err)
	}

	oidcAdmin := &db.User{DisplayName: "SSO admin", Email: "sso-admin@test.local", Role: "admin", IsActive: true, OIDCProvider: "test-idp", OIDCSub: "sub-1"}
	if err := e.deps.users.Create(context.Background(), oidcAdmin); err != nil {
		t.Fatal(err)
	}

	t.Run("non-admin", func(t *testing.T) {
		assertStatus(t, exportKit(t, e, e.tokenForUser(t, userID, "user"), "test-password-123", kitTestPassphrase), http.StatusForbidden)
		assertStatus(t, e.get(t, "/api/v1/settings/recovery-kit", e.tokenForUser(t, userID, "user")), http.StatusForbidden)
	})
	t.Run("unauthenticated", func(t *testing.T) {
		assertStatus(t, exportKit(t, e, "", "test-password-123", kitTestPassphrase), http.StatusUnauthorized)
	})
	// Today an API token always acts as role "user", so the admin group
	// refuses it first; TestRequireSession_AdminToken covers the layer that
	// holds if a token scope ever carries the admin role.
	t.Run("API token, status", func(t *testing.T) {
		assertStatus(t, e.get(t, "/api/v1/settings/recovery-kit", plain), http.StatusForbidden)
	})
	t.Run("API token, export", func(t *testing.T) {
		resp := exportKit(t, e, plain, "test-password-123", kitTestPassphrase)
		assertStatus(t, resp, http.StatusForbidden)
	})
	t.Run("wrong password", func(t *testing.T) {
		assertStatus(t, exportKit(t, e, session, "not-the-password", kitTestPassphrase), http.StatusBadRequest)
		if got := kitAudit(t, e, "recovery_kit.export_failed"); len(got) == 0 || !strings.Contains(got[len(got)-1].Details, "wrong_password") {
			t.Errorf("no failed-export audit for a wrong password: %+v", got)
		}
	})
	t.Run("weak passphrase", func(t *testing.T) {
		// Two cases: the route allows five POSTs a minute per address, and
		// this test sends exactly five. TestValidatePassphrase has the rest.
		for _, p := range []string{"short", "aaaaaaaaaaaaaaaaaaaaaaa"} {
			assertStatus(t, exportKit(t, e, session, "test-password-123", p), http.StatusBadRequest)
		}
	})
	t.Run("OIDC admin", func(t *testing.T) {
		assertErrorCode(t, exportKit(t, e, e.tokenForUser(t, oidcAdmin.ID, "admin"), "", kitTestPassphrase), http.StatusForbidden, "local_account_required")
	})
	t.Run("admin in the token, demoted in the database", func(t *testing.T) {
		assertStatus(t, exportKit(t, e, e.tokenForUser(t, userID, "admin"), "test-password-123", kitTestPassphrase), http.StatusForbidden)
	})

	if got := kitAudit(t, e, "recovery_kit.export"); len(got) != 0 {
		t.Errorf("a refused request recorded an export: %+v", got)
	}
	if st, err := recoverykit.LoadStatus(context.Background(), recoverykit.Source{Destinations: e.deps.dests, Settings: e.deps.settings}); err != nil || st.Generated {
		t.Errorf("a refused request recorded a kit: %+v %v", st, err)
	}
}

// TestRecoveryKit_RateLimitedPerAccount checks that a stolen session gets a
// handful of password guesses per account, whatever address it comes from:
// the handler is called directly, so the per-address route limit is out of
// the way.
func TestRecoveryKit_RateLimitedPerAccount(t *testing.T) {
	e := newTestEnv(t)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	h := NewRecoveryKitHandler(recoverykit.Source{Destinations: e.deps.dests, Settings: e.deps.settings}, e.deps.users, e.deps.audit, recoverykit.NewStore(e.deps.gdb), zap.NewNop())
	claims := &auth.Claims{UserID: adminID.String(), Email: "kit-admin@test.local", Role: "admin"}
	for i := 0; i <= recoveryKitAttempts; i++ {
		body := strings.NewReader(`{"current_password":"wrong-guess","passphrase":"` + kitTestPassphrase + `"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/settings/recovery-kit", body)
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUser, claims))
		rec := httptest.NewRecorder()
		h.Export(rec, req)
		want := http.StatusBadRequest
		if i == recoveryKitAttempts {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("attempt %d: status %d, want %d", i+1, rec.Code, want)
		}
	}
}

// TestRequireSession_AdminToken checks the session-only layer by itself: a
// request carrying an API token is refused whatever role its claims have.
func TestRequireSession_AdminToken(t *testing.T) {
	reached := false
	h := RequireSession(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/settings/recovery-kit", nil)
	ctx := context.WithValue(req.Context(), contextKeyUser, &auth.Claims{UserID: "u", Role: "admin"})
	ctx = context.WithValue(ctx, contextKeyAPIToken, &db.APIToken{Scope: "admin"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	if rec.Code != http.StatusForbidden || reached || !strings.Contains(rec.Body.String(), "api_token_forbidden") {
		t.Errorf("token request: status %d, reached %v, body %s", rec.Code, reached, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(context.Background(), contextKeyUser, &auth.Claims{Role: "admin"})))
	if !reached {
		t.Error("a session request did not reach the handler")
	}
}

// TestRecoveryKit_SecondFactor: an admin with two-factor enabled must give a
// current authenticator code as well as the password. The status tells the
// form to ask for it; without it, or with a wrong one, nothing is exported.
func TestRecoveryKit_SecondFactor(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	secret := enable2FA(t, e.deps, adminID)
	session := e.tokenForUser(t, adminID, "admin")

	var st recoverykit.Status
	resp := e.get(t, "/api/v1/settings/recovery-kit", session)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &st)
	if !st.SecondFactorRequired {
		t.Error("status does not ask for the second factor")
	}

	wrong := "000000"
	if currentCode(t, secret) == wrong {
		wrong = "111111"
	}
	for name, code := range map[string]string{"missing": "", "wrong": wrong, "not a code": "abc"} {
		resp := e.post(t, "/api/v1/settings/recovery-kit", session, map[string]string{
			"current_password": "test-password-123",
			"totp_code":        code,
			"passphrase":       kitTestPassphrase,
		})
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "second_factor_required") {
			t.Errorf("%s code: status %d, body %s", name, resp.StatusCode, body)
		}
		if strings.Contains(string(body), "BEGIN AGE") {
			t.Errorf("%s code: a kit was returned", name)
		}
	}
	if got := kitAudit(t, e, "recovery_kit.export"); len(got) != 0 {
		t.Fatalf("an export was recorded without the second factor: %+v", got)
	}
	failed := kitAudit(t, e, "recovery_kit.export_failed")
	if len(failed) != 3 || !strings.Contains(failed[0].Details, "wrong_second_factor") {
		t.Errorf("failed-export audit = %+v", failed)
	}

	resp = e.post(t, "/api/v1/settings/recovery-kit", session, map[string]string{
		"current_password": "test-password-123",
		"totp_code":        currentCode(t, secret),
		"passphrase":       kitTestPassphrase,
	})
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
}

// TestRecoveryKit_WithheldWhenNotRecorded: when the audit entry and the
// export record cannot be written, no kit leaves the server.
func TestRecoveryKit_WithheldWhenNotRecorded(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	session := e.tokenForUser(t, adminID, "admin")
	if err := e.deps.gdb.Migrator().DropTable(&db.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	resp := exportKit(t, e, session, "test-password-123", kitTestPassphrase)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(string(body), "BEGIN AGE") {
		t.Fatalf("status %d, kit in body %v", resp.StatusCode, strings.Contains(string(body), "BEGIN AGE"))
	}
	if st, err := recoverykit.LoadStatus(context.Background(), recoverykit.Source{Destinations: e.deps.dests, Settings: e.deps.settings}); err != nil || st.Generated {
		t.Errorf("an unaudited export was recorded: %+v %v", st, err)
	}
}

// TestRecoveryKit_TOTPSingleUse: an authenticator code exports once. The same
// code again, still inside its validity window, is refused.
func TestRecoveryKit_TOTPSingleUse(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	secret := enable2FA(t, e.deps, adminID)
	session := e.tokenForUser(t, adminID, "admin")

	code := currentCode(t, secret)
	body := map[string]string{"current_password": "test-password-123", "totp_code": code, "passphrase": kitTestPassphrase}
	resp := e.post(t, "/api/v1/settings/recovery-kit", session, body)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)

	resp = e.post(t, "/api/v1/settings/recovery-kit", session, body)
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "second_factor_required") || strings.Contains(string(got), "BEGIN AGE") {
		t.Errorf("replayed code: status %d, body %s", resp.StatusCode, got)
	}
	if n := len(kitAudit(t, e, "recovery_kit.export")); n != 1 {
		t.Errorf("%d exports recorded, want 1", n)
	}

	// Deleting the account removes its step record.
	key := totpStepKeyPrefix + adminID.String()
	if _, err := e.deps.settings.Get(context.Background(), key); err != nil {
		t.Fatalf("no step record after an export: %v", err)
	}
	resp = e.del(t, "/api/v1/users/"+adminID.String(), e.adminToken(t))
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := e.deps.settings.Get(context.Background(), key); err == nil {
		t.Error("the step record outlived the account")
	}
}

// TestRecoveryKit_TwoFactorRecentlyDisabled: an account whose second factor
// was removed (by itself, with the password and one code, or by an
// administrator) cannot export for a cooling-off period, even with the right
// password and no code to ask for.
func TestRecoveryKit_TwoFactorRecentlyDisabled(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	secret := enable2FA(t, e.deps, adminID)
	session := e.tokenForUser(t, adminID, "admin")

	// The second factor is turned off...
	resp := e.post(t, "/api/v1/auth/2fa/disable", session, map[string]string{"password": "test-password-123", "code": currentCode(t, secret)})
	assertStatus(t, resp, http.StatusNoContent)

	// ...but the export then refuses, and says until when.
	resp = exportKit(t, e, session, "test-password-123", kitTestPassphrase)
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(got), "two_factor_recently_disabled") ||
		!strings.Contains(string(got), "exported again from") || strings.Contains(string(got), "BEGIN AGE") {
		t.Fatalf("export right after disabling 2FA: status %d, body %s", resp.StatusCode, got)
	}
	failed := kitAudit(t, e, "recovery_kit.export_failed")
	if len(failed) != 1 || !strings.Contains(failed[0].Details, "two_factor_recently_disabled") {
		t.Errorf("failed-export audit = %+v", failed)
	}
	var st recoverykit.Status
	resp = e.get(t, "/api/v1/settings/recovery-kit", session)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &st)
	if st.ExportBlockedUntil == nil || st.ExportBlockedUntil.Before(time.Now().Add(RecoveryKitTwoFactorCooloff-time.Minute)) {
		t.Errorf("status export_blocked_until = %v, want about %v from now", st.ExportBlockedUntil, RecoveryKitTwoFactorCooloff)
	}

	// Once the cooling-off period is over, the export works again.
	u, err := e.deps.users.GetByID(context.Background(), adminID)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-RecoveryKitTwoFactorCooloff - time.Minute)
	u.TwoFactorDisabledAt = &past
	if err := e.deps.users.Update(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	resp = exportKit(t, e, session, "test-password-123", kitTestPassphrase)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
}

// TestRecoveryKit_TwoFactorResetByAdmin: an administrator's reset of another
// admin's second factor starts the same cooling-off period.
func TestRecoveryKit_TwoFactorResetByAdmin(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	resetterID := createDBUser(t, e.deps, "resetter@test.local", "admin")
	targetID := createDBUser(t, e.deps, "target@test.local", "admin")
	enable2FA(t, e.deps, targetID)

	resp := e.post(t, fmt.Sprintf("/api/v1/users/%s/2fa/reset", targetID), e.tokenForUser(t, resetterID, "admin"), nil)
	if resp.StatusCode/100 != 2 {
		t.Fatalf("admin reset: status %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = exportKit(t, e, e.tokenForUser(t, targetID, "admin"), "test-password-123", kitTestPassphrase)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusForbidden)

	// An account that never had two-factor is not held back.
	resp = exportKit(t, e, e.tokenForUser(t, resetterID, "admin"), "test-password-123", kitTestPassphrase)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
}

// TestRecoveryKit_CodeUsedElsewhereCannotExport: the export shares the
// record of accepted authenticator codes with the login, so a code that
// signed in cannot export the kit, and a code that exported cannot sign in.
func TestRecoveryKit_CodeUsedElsewhereCannotExport(t *testing.T) {
	e := newTestEnv(t)
	seedKitDestination(t, e)
	adminID := createDBUser(t, e.deps, "kit-admin@test.local", "admin")
	secret := enable2FA(t, e.deps, adminID)
	session := e.tokenForUser(t, adminID, "admin")

	code := currentCode(t, secret)
	out := loginStepOne(t, e, "kit-admin@test.local")
	assertStatus(t, e.post(t, "/api/v1/auth/login/2fa", "", map[string]string{"challenge_token": out.ChallengeToken, "code": code}), http.StatusOK)

	body := map[string]string{"current_password": "test-password-123", "totp_code": code, "passphrase": kitTestPassphrase}
	resp := e.post(t, "/api/v1/settings/recovery-kit", session, body)
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || strings.Contains(string(got), "BEGIN AGE") {
		t.Fatalf("export with the login code: status %d, kit returned %v", resp.StatusCode, strings.Contains(string(got), "BEGIN AGE"))
	}

	next := codeAt(t, secret, time.Now().Add(30*time.Second))
	body["totp_code"] = next
	resp = e.post(t, "/api/v1/settings/recovery-kit", session, body)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)

	out = loginStepOne(t, e, "kit-admin@test.local")
	assertStatus(t, e.post(t, "/api/v1/auth/login/2fa", "", map[string]string{"challenge_token": out.ChallengeToken, "code": next}), http.StatusBadRequest)
}
