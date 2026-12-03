package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// setJobCreatedAt moves a job's creation time, which the date filters read.
func setJobCreatedAt(t *testing.T, deps *testDeps, job *db.Job, at time.Time) {
	t.Helper()
	if err := deps.gdb.Model(&db.Job{}).Where("id = ?", job.ID).Update("created_at", at).Error; err != nil {
		t.Fatalf("set created_at: %v", err)
	}
}

func TestJobHandler_List_DateRange(t *testing.T) {
	e := newTestEnv(t)
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{day.Add(-time.Hour), day, day.Add(23 * time.Hour), day.Add(24 * time.Hour)} {
		setJobCreatedAt(t, e.deps, createDBJob(t, e.deps), at)
	}

	tests := []struct {
		query string
		want  int64
	}{
		{"from=2026-03-10T00:00:00Z", 3},
		{"to=2026-03-10T00:00:00Z", 1},
		{"from=2026-03-10T00:00:00Z&to=2026-03-11T00:00:00Z", 2},
		// An offset is honoured: midnight in UTC+01:00 is 23:00 UTC the day before.
		{"from=2026-03-10T00:00:00%2B01:00", 4},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			resp := e.get(t, "/api/v1/jobs?"+tt.query, e.adminToken(t))
			assertStatus(t, resp, http.StatusOK)
			var data struct {
				Total int64 `json:"total"`
			}
			decodeData(t, resp, &data)
			if data.Total != tt.want {
				t.Errorf("total = %d, want %d", data.Total, tt.want)
			}
		})
	}

	for _, bad := range []string{"from=yesterday", "to=2026-03-10", "from=2026-03-11T00:00:00Z&to=2026-03-10T00:00:00Z"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			resp := e.get(t, "/api/v1/jobs?"+bad, e.adminToken(t))
			assertStatus(t, resp, http.StatusBadRequest)
		})
	}
}

func TestJobHandler_Counts(t *testing.T) {
	e := newTestEnv(t)
	failed := createDBJobWith(t, e.deps, "backup", "failed")
	createDBJobWith(t, e.deps, "backup", "succeeded")
	createDBJobWith(t, e.deps, "backup", "succeeded")
	createDBJobWith(t, e.deps, "check", "failed")
	setJobCreatedAt(t, e.deps, failed, time.Now().Add(-48*time.Hour))

	get := func(t *testing.T, query string) jobCountsResponse {
		t.Helper()
		resp := e.get(t, "/api/v1/jobs/counts?"+query, e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data jobCountsResponse
		decodeData(t, resp, &data)
		return data
	}

	t.Run("counts every job without filters", func(t *testing.T) {
		got := get(t, "")
		if got.Status["failed"] != 2 || got.Status["succeeded"] != 2 || got.Type["backup"] != 3 || got.Type["check"] != 1 {
			t.Errorf("counts = %+v", got)
		}
	})

	t.Run("status counts ignore the status filter and keep the others", func(t *testing.T) {
		got := get(t, "status=failed&type=backup")
		if got.Status["failed"] != 1 || got.Status["succeeded"] != 2 {
			t.Errorf("status counts = %v, want failed 1, succeeded 2", got.Status)
		}
		if got.Type["backup"] != 1 || got.Type["check"] != 1 {
			t.Errorf("type counts = %v, want backup 1, check 1", got.Type)
		}
	})

	t.Run("applies the date range", func(t *testing.T) {
		got := get(t, "from="+time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339))
		if got.Status["failed"] != 1 || got.Type["backup"] != 2 {
			t.Errorf("counts = %+v, want the old failed backup left out", got)
		}
	})

	t.Run("applies the calendar day", func(t *testing.T) {
		got := get(t, "day="+time.Now().Add(-48*time.Hour).UTC().Format("2006-01-02"))
		if got.Status["failed"] != 1 || got.Status["succeeded"] != 0 || got.Type["backup"] != 1 || got.Type["check"] != 0 {
			t.Errorf("counts = %+v, want only the backdated failed backup", got)
		}
	})

	t.Run("rejects an invalid day", func(t *testing.T) {
		resp := e.get(t, "/api/v1/jobs/counts?day=2026-13-40", e.adminToken(t))
		assertStatus(t, resp, http.StatusBadRequest)
	})

	t.Run("rejects an invalid filter", func(t *testing.T) {
		resp := e.get(t, "/api/v1/jobs/counts?status=nope", e.adminToken(t))
		assertStatus(t, resp, http.StatusBadRequest)
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		resp := e.get(t, "/api/v1/jobs/counts", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}
