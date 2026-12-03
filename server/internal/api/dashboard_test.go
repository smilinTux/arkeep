package api

import (
	"net/http"
	"testing"
	"time"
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
		} `json:"machines"`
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
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/dashboard/health", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}
