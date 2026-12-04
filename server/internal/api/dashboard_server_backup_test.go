package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// statusOnlySelfBackup answers Status with a fixed status and refuses the
// rest.
type statusOnlySelfBackup struct{ st selfbackup.Status }

var errNotInTest = errors.New("not used in this test")

func (f statusOnlySelfBackup) Status(context.Context) (selfbackup.Status, error) { return f.st, nil }
func (statusOnlySelfBackup) Reload(context.Context) error                        { return nil }
func (statusOnlySelfBackup) TriggerNow(context.Context, string) (*db.Job, error) {
	return nil, errNotInTest
}
func (statusOnlySelfBackup) EnsureKey(context.Context) (selfbackup.Keyring, error) {
	return nil, errNotInTest
}
func (statusOnlySelfBackup) RotateKey(context.Context) (selfbackup.Keyring, error) {
	return nil, errNotInTest
}
func (statusOnlySelfBackup) RetireKey(context.Context, string, bool) (selfbackup.Keyring, error) {
	return nil, errNotInTest
}

// TestDashboardHandler_HealthServerBackup checks that the fleet health
// carries the server self-backup, judged like a policy, for an admin session
// only: never for the user role, and never for an API token of any scope,
// like the self-backup settings themselves.
func TestDashboardHandler_HealthServerBackup(t *testing.T) {
	success := time.Now().Add(-72 * time.Hour).UTC()
	type serverBackup struct {
		Health          string  `json:"health"`
		Enabled         bool    `json:"enabled"`
		Overdue         bool    `json:"overdue"`
		LastJobID       string  `json:"last_job_id"`
		LastSuccessAt   *string `json:"last_success_at"`
		StaleAfterHours int     `json:"stale_after_hours"`
	}
	type health struct {
		ServerBackup *serverBackup `json:"server_backup"`
	}
	fetch := func(t *testing.T, st selfbackup.Status, token func(e *testEnv) string) *serverBackup {
		t.Helper()
		e := newTestEnvWithConfig(t, func(c *RouterConfig) { c.SelfBackup = statusOnlySelfBackup{st} })
		resp := e.get(t, "/api/v1/dashboard/health", token(e))
		assertStatus(t, resp, http.StatusOK)
		var data health
		decodeData(t, resp, &data)
		return data.ServerBackup
	}
	status := func(enabled bool, last string, overdue bool) selfbackup.Status {
		st := selfbackup.Status{Overdue: overdue, StaleAfterHours: 48}
		st.Enabled = enabled
		st.LastStatus, st.LastJobID, st.LastSuccessAt = last, "job-1", &success
		st.Failing = st.Outcome.Failing()
		return st
	}
	admin := func(e *testEnv) string { return e.adminToken(t) }

	for _, tt := range []struct {
		name string
		st   selfbackup.Status
		want string
	}{
		{"off", status(false, "", false), "idle"},
		{"last run failed", status(true, "failed", true), "failing"},
		{"last run interrupted", status(true, "interrupted", false), "failing"},
		{"last run cancelled", status(true, "cancelled", false), "failing"},
		{"overdue", status(true, "succeeded", true), "stale"},
		{"on time", status(true, "succeeded", false), "healthy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := fetch(t, tt.st, admin)
			if got == nil {
				t.Fatal("server_backup missing for an admin session")
			}
			if got.Health != tt.want || got.StaleAfterHours != 48 || got.LastJobID != "job-1" || got.LastSuccessAt == nil {
				t.Errorf("server_backup = %+v, want health %q", got, tt.want)
			}
		})
	}

	t.Run("no job to link after a tick that started none", func(t *testing.T) {
		st := status(true, "failed", false)
		st.LastJobID = uuid.Nil.String()
		if got := fetch(t, st, admin); got == nil || got.LastJobID != "" || got.Health != "failing" {
			t.Errorf("server_backup = %+v, want failing without a job id", got)
		}
	})

	t.Run("absent for the user role", func(t *testing.T) {
		if got := fetch(t, status(true, "failed", true), func(e *testEnv) string { return e.userToken(t) }); got != nil {
			t.Errorf("server_backup = %+v for the user role", got)
		}
	})
	for _, scope := range []string{auth.APITokenScopeRead, auth.APITokenScopeOperate, auth.APITokenScopeWrite} {
		t.Run("absent for an admin "+scope+" token", func(t *testing.T) {
			got := fetch(t, status(true, "failed", true), func(e *testEnv) string {
				return createDBAPITokenWithScope(t, e.deps, createDBUser(t, e.deps, "admin@test.local", "admin"), scope)
			})
			if got != nil {
				t.Errorf("server_backup = %+v for an API token", got)
			}
		})
	}
}
