package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

func TestDashboardHandler_Get(t *testing.T) {
	t.Run("returns 200 with dashboard stats for admin", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard", e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)

		var data struct {
			AgentsTotal    int64 `json:"agents_total"`
			PoliciesTotal  int64 `json:"policies_total"`
			SnapshotsTotal int64 `json:"snapshots_total"`
			JobActivity    []any `json:"job_activity"`
			SizeActivity   []any `json:"size_activity"`
		}
		decodeData(t, resp, &data)
		// All counters start at zero on a fresh DB.
		if data.AgentsTotal != 0 {
			t.Errorf("agents_total = %d, want 0", data.AgentsTotal)
		}
		// Activity arrays must be present (7-day window).
		if data.JobActivity == nil {
			t.Error("job_activity is nil, want non-nil array")
		}
	})

	t.Run("returns 200 for regular user (not admin-only)", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})

	t.Run("reflects created agents in total count", func(t *testing.T) {
		e := newTestEnv(t)
		createDBAgent(t, e.deps, "agent-1")
		createDBAgent(t, e.deps, "agent-2")

		resp := e.get(t, "/api/v1/dashboard", e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)

		var data struct {
			AgentsTotal int64 `json:"agents_total"`
		}
		decodeData(t, resp, &data)
		if data.AgentsTotal != 2 {
			t.Errorf("agents_total = %d, want 2", data.AgentsTotal)
		}
	})
}

// TestDashboardHandler_RestoreTests: each policy with restore tests on counts
// once, by the worst thing its last tests say.
func TestDashboardHandler_RestoreTests(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	agent := createDBAgent(t, e.deps, "web")
	dest := createDBDestination(t, e.deps, "nas", "local")
	now := time.Now().UTC()
	monthAgo := now.AddDate(0, 0, -30)

	for _, tc := range []struct {
		name, mode, status string
		passedAt           *time.Time
	}{
		{"off", restoretest.ModeOff, restoretest.StatusFailed, nil},
		{"never tested", restoretest.ModeRestore, "", nil},
		{"passed", restoretest.ModeRestore, restoretest.StatusPassed, &now},
		{"overdue", restoretest.ModeRestore, restoretest.StatusSkippedDisk, &monthAgo},
		{"failed and overdue", restoretest.ModeRestoreVerify, restoretest.StatusFailed, &monthAgo},
		{"incomplete", restoretest.ModeRestore, restoretest.StatusSkippedSize, &now},
	} {
		policy := createDBPolicy(t, e.deps, tc.name, agent.ID)
		policy.RestoreTestMode, policy.RestoreTestSchedule = tc.mode, "0 5 * * 0"
		if err := e.deps.policies.Update(ctx, policy); err != nil {
			t.Fatalf("update policy: %v", err)
		}
		if err := e.deps.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
			t.Fatalf("attach destination: %v", err)
		}
		record := func(status string, at time.Time) {
			t.Helper()
			if _, err := e.deps.policies.RecordRestoreTest(ctx, policy.ID, dest.ID, uuid.New(), status, 0, at); err != nil {
				t.Fatalf("RecordRestoreTest: %v", err)
			}
		}
		if tc.passedAt != nil {
			record(restoretest.StatusPassed, *tc.passedAt)
		}
		if tc.status != "" {
			record(tc.status, now)
		}
	}

	resp := e.get(t, "/api/v1/dashboard", e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var got restoreTestCounts
	decodeData(t, resp, &got)
	if want := (restoreTestCounts{Enabled: 5, Failed: 1, Overdue: 1, Incomplete: 1}); got != want {
		t.Errorf("restore tests = %+v, want %+v", got, want)
	}
}
