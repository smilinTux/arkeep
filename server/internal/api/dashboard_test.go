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

func TestDashboardHandler_Activity(t *testing.T) {
	type activity struct {
		Days        int `json:"days"`
		JobActivity []struct {
			Date      string `json:"date"`
			Succeeded int64  `json:"succeeded"`
			Failed    int64  `json:"failed"`
		} `json:"job_activity"`
		SizeActivity []struct {
			Date      string `json:"date"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"size_activity"`
	}

	t.Run("defaults to 7 days", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/activity", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data activity
		decodeData(t, resp, &data)
		if data.Days != 7 || len(data.JobActivity) != 7 || len(data.SizeActivity) != 7 {
			t.Errorf("days %d, %d job days, %d size days; want 7 each", data.Days, len(data.JobActivity), len(data.SizeActivity))
		}
	})

	t.Run("returns the asked window, ending today", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/activity?days=30", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data activity
		decodeData(t, resp, &data)
		if data.Days != 30 || len(data.JobActivity) != 30 || len(data.SizeActivity) != 30 {
			t.Fatalf("days %d, %d job days, %d size days; want 30 each", data.Days, len(data.JobActivity), len(data.SizeActivity))
		}
		if today := time.Now().UTC().Format("2006-01-02"); data.JobActivity[29].Date != today {
			t.Errorf("last day = %s, want today %s", data.JobActivity[29].Date, today)
		}
	})

	t.Run("rejects a window outside 1 to 90 days", func(t *testing.T) {
		e := newTestEnv(t)
		for _, q := range []string{"0", "91", "-3", "week", "7.5"} {
			resp := e.get(t, "/api/v1/dashboard/activity?days="+q, e.userToken(t))
			assertStatus(t, resp, http.StatusBadRequest)
		}
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/activity", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}

func TestDashboardHandler_Health(t *testing.T) {
	type health struct {
		GeneratedAt string `json:"generated_at"`
		Days        int    `json:"days"`
		Machines    []struct {
			AgentID       string  `json:"agent_id"`
			Name          string  `json:"name"`
			Health        string  `json:"health"`
			LastSuccessAt *string `json:"last_success_at"`
			Days          []struct {
				Date    string `json:"date"`
				Failed  int64  `json:"failed"`
				Partial int64  `json:"partial"`
			} `json:"days"`
			Policies []struct {
				PolicyID            string `json:"policy_id"`
				Health              string `json:"health"`
				StaleAfterHours     int    `json:"stale_after_hours"`
				FailingDestinations []any  `json:"failing_destinations"`
				LastJob             *struct {
					ID      string `json:"id"`
					Status  string `json:"status"`
					Partial bool   `json:"partial"`
				} `json:"last_job"`
			} `json:"policies"`
			OverdueMaintenance []struct {
				DestinationID string `json:"destination_id"`
				Kind          string `json:"kind"`
			} `json:"overdue_maintenance"`
		} `json:"machines"`
		Destinations []struct {
			DestinationID string  `json:"destination_id"`
			Health        string  `json:"health"`
			AgentID       *string `json:"agent_id"`
			Retention     *struct {
				Overdue         bool    `json:"overdue"`
				LastSuccessAt   *string `json:"last_success_at"`
				StaleAfterHours int     `json:"stale_after_hours"`
			} `json:"retention"`
			Check *struct{} `json:"check"`
		} `json:"destinations"`
	}

	t.Run("judges each machine, readable by the user role", func(t *testing.T) {
		e := newTestEnv(t)
		job := createDBJobWith(t, e.deps, "backup", "failed")
		resp := e.get(t, "/api/v1/dashboard/health", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data health
		decodeData(t, resp, &data)

		if data.Days != 14 || data.GeneratedAt == "" {
			t.Errorf("days %d, generated_at %q; want 14 and a time", data.Days, data.GeneratedAt)
		}
		if len(data.Machines) != 1 {
			t.Fatalf("got %d machines, want 1", len(data.Machines))
		}
		m := data.Machines[0]
		if m.AgentID != job.AgentID.String() || m.Health != "failing" || m.LastSuccessAt != nil || len(m.Days) != 14 {
			t.Errorf("machine = %+v, want agent %s failing, never succeeded, 14 days", m, job.AgentID)
		}
		if len(m.Policies) != 1 {
			t.Fatalf("got %d policies, want 1", len(m.Policies))
		}
		p := m.Policies[0]
		if p.PolicyID != job.PolicyID.String() || p.Health != "failing" || p.StaleAfterHours != 48 {
			t.Errorf("policy = %+v, want %s failing with a 48 h limit", p, job.PolicyID)
		}
		if p.LastJob == nil || p.LastJob.ID != job.ID.String() || p.LastJob.Status != "failed" || p.LastJob.Partial {
			t.Errorf("last job = %+v, want %s failed", p.LastJob, job.ID)
		}
		if p.FailingDestinations == nil {
			t.Error("failing_destinations is null, want an empty list")
		}
		if m.OverdueMaintenance == nil || data.Destinations == nil {
			t.Error("overdue_maintenance or destinations is null, want an empty list")
		}
	})

	t.Run("reports overdue retention on the destination and its maintenance machine", func(t *testing.T) {
		e := newTestEnv(t)
		agent := createDBAgent(t, e.deps, "maint")
		dest := createDBDestination(t, e.deps, "offsite", "local")
		if err := e.deps.gdb.Model(dest).Updates(map[string]any{
			"retention_enabled": true, "retention_schedule": "0 3 * * *", "retention_agent_id": agent.ID,
			"created_at": time.Now().UTC().Add(-30 * 24 * time.Hour),
		}).Error; err != nil {
			t.Fatalf("set retention: %v", err)
		}
		resp := e.get(t, "/api/v1/dashboard/health", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data health
		decodeData(t, resp, &data)

		if len(data.Destinations) != 1 {
			t.Fatalf("got %d destinations, want 1", len(data.Destinations))
		}
		d := data.Destinations[0]
		if d.DestinationID != dest.ID.String() || d.Health != "stale" || d.AgentID == nil || *d.AgentID != agent.ID.String() ||
			d.Retention == nil || !d.Retention.Overdue || d.Retention.LastSuccessAt != nil || d.Retention.StaleAfterHours != 48 || d.Check != nil {
			t.Errorf("destination = %+v, want offsite stale, retention overdue (48 h), never run, no check", d)
		}
		if len(data.Machines) != 1 || data.Machines[0].Health != "stale" || len(data.Machines[0].OverdueMaintenance) != 1 ||
			data.Machines[0].OverdueMaintenance[0].Kind != "retention" {
			t.Errorf("machines = %+v, want maint stale with the overdue retention", data.Machines)
		}
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/health", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}

func TestDashboardHandler_Calendar(t *testing.T) {
	type calendar struct {
		Days  int     `json:"days"`
		Since *string `json:"since"`
		Items []struct {
			Date      string `json:"date"`
			Succeeded int64  `json:"succeeded"`
			Failed    int64  `json:"failed"`
			Missed    int64  `json:"missed"`
		} `json:"items"`
	}

	t.Run("defaults to 365 days of the fleet, ending today", func(t *testing.T) {
		e := newTestEnv(t)
		job := createDBJobWith(t, e.deps, "backup", "failed")
		resp := e.get(t, "/api/v1/dashboard/calendar", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data calendar
		decodeData(t, resp, &data)
		if data.Days != 365 || len(data.Items) != 365 || data.Since == nil {
			t.Fatalf("days %d, %d items, since %v; want 365, 365 and a start", data.Days, len(data.Items), data.Since)
		}
		if last := data.Items[364]; last.Date != time.Now().UTC().Format("2006-01-02") || last.Failed != 1 {
			t.Errorf("today = %+v, want today with the failed backup", last)
		}

		resp = e.get(t, "/api/v1/dashboard/calendar?days=7&policy_id="+job.PolicyID.String(), e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		decodeData(t, resp, &data)
		if data.Days != 7 || len(data.Items) != 7 || data.Items[6].Failed != 1 {
			t.Errorf("policy calendar = %+v, want 7 days with today's failure", data)
		}
	})

	t.Run("rejects a bad window or scope", func(t *testing.T) {
		e := newTestEnv(t)
		id := "0190a0a0-0000-7000-8000-000000000000"
		for _, q := range []string{"days=0", "days=372", "days=year", "agent_id=nope", "agent_id=" + id + "&policy_id=" + id} {
			resp := e.get(t, "/api/v1/dashboard/calendar?"+q, e.userToken(t))
			assertStatus(t, resp, http.StatusBadRequest)
		}
	})

	t.Run("returns 404 for an unknown policy", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/calendar?policy_id=0190a0a0-0000-7000-8000-000000000000", e.userToken(t))
		assertStatus(t, resp, http.StatusNotFound)
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/calendar", "")
		assertStatus(t, resp, http.StatusUnauthorized)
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
