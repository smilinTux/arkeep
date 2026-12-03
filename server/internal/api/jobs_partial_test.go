package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// addJobDestinations gives job one destination result per status.
func addJobDestinations(t *testing.T, deps *testDeps, job *db.Job, statuses ...string) {
	t.Helper()
	ctx := context.Background()
	for _, status := range statuses {
		dest := &db.Destination{Name: "dest-" + uuid.NewString(), Type: "local", Config: "{}", Enabled: true}
		if err := deps.dests.Create(ctx, dest); err != nil {
			t.Fatalf("create destination: %v", err)
		}
		if err := deps.jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: dest.ID, Status: status}); err != nil {
			t.Fatalf("create job destination: %v", err)
		}
	}
}

type partialJob struct {
	ID                 string `json:"id"`
	Status             string `json:"status"`
	Partial            bool   `json:"partial"`
	DestinationResults *struct {
		Total     int64 `json:"total"`
		Succeeded int64 `json:"succeeded"`
		Failed    int64 `json:"failed"`
	} `json:"destination_results"`
}

// TestJobPartialSuccess: a failed job that still succeeded on one of its
// destinations is flagged partial in the job list, the job detail and the
// policies' recent runs; its status stays "failed".
func TestJobPartialSuccess(t *testing.T) {
	e := newTestEnv(t)
	partial := createDBJobWith(t, e.deps, "backup", "failed")
	addJobDestinations(t, e.deps, partial, "succeeded", "failed")
	failed := createDBJobWith(t, e.deps, "backup", "failed")
	addJobDestinations(t, e.deps, failed, "failed", "failed")
	succeeded := createDBJobWith(t, e.deps, "backup", "succeeded")
	addJobDestinations(t, e.deps, succeeded, "succeeded", "succeeded")
	bare := createDBJobWith(t, e.deps, "backup", "failed") // no destination rows

	want := map[string]struct {
		partial                   bool
		total, succeeded, failing int64
	}{
		partial.ID.String():   {true, 2, 1, 1},
		failed.ID.String():    {false, 2, 0, 2},
		succeeded.ID.String(): {false, 2, 2, 0},
		bare.ID.String():      {false, 0, 0, 0},
	}
	check := func(where string, j partialJob) {
		t.Helper()
		w, ok := want[j.ID]
		if !ok {
			return
		}
		if j.Partial != w.partial {
			t.Errorf("%s: job %s partial = %v, want %v", where, j.ID, j.Partial, w.partial)
		}
		if w.total == 0 {
			if j.DestinationResults != nil {
				t.Errorf("%s: job %s has destination results %+v, want none", where, j.ID, *j.DestinationResults)
			}
			return
		}
		if r := j.DestinationResults; r == nil || r.Total != w.total || r.Succeeded != w.succeeded || r.Failed != w.failing {
			t.Errorf("%s: job %s destination results = %+v, want %d/%d/%d", where, j.ID, r, w.total, w.succeeded, w.failing)
		}
		if j.ID == partial.ID.String() && j.Status != "failed" {
			t.Errorf("%s: partial job status = %q, want failed", where, j.Status)
		}
	}

	resp := e.get(t, "/api/v1/jobs", e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var list struct {
		Items []partialJob `json:"items"`
	}
	decodeData(t, resp, &list)
	if len(list.Items) != 4 {
		t.Fatalf("listed %d jobs, want 4", len(list.Items))
	}
	for _, j := range list.Items {
		check("list", j)
	}

	resp = e.get(t, "/api/v1/jobs/"+partial.ID.String(), e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var detail partialJob
	decodeData(t, resp, &detail)
	check("detail", detail)

	resp = e.get(t, "/api/v1/policies", e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var policies struct {
		Items []struct {
			RecentJobs []partialJob `json:"recent_jobs"`
		} `json:"items"`
	}
	decodeData(t, resp, &policies)
	seen := 0
	for _, p := range policies.Items {
		for _, j := range p.RecentJobs {
			check("policy recent runs", j)
			seen++
		}
	}
	if seen != 4 {
		t.Errorf("policies list returned %d recent runs, want 4", seen)
	}
}
