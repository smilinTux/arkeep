package api

import (
	"net/http"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/jobprogress"
)

// TestJobHandler_Progress checks that the job list and the job detail carry
// the last progress reported for a running job, and none for other jobs even
// when a stale one is still recorded.
func TestJobHandler_Progress(t *testing.T) {
	e := newTestEnv(t)
	running := createDBJobWith(t, e.deps, "backup", "running")
	done := createDBJobWith(t, e.deps, "backup", "succeeded")
	e.progress.Update(running.ID.String(), jobprogress.Progress{
		DestinationID: "d-1", PercentDone: 0.58, BytesDone: 2436, TotalBytes: 4200, SecondsRemaining: 41,
	})
	e.progress.Update(done.ID.String(), jobprogress.Progress{PercentDone: 0.9})

	type progress struct {
		DestinationID    string  `json:"destination_id"`
		PercentDone      float64 `json:"percent_done"`
		BytesDone        uint64  `json:"bytes_done"`
		SecondsRemaining uint64  `json:"seconds_remaining"`
		UpdatedAt        string  `json:"updated_at"`
	}
	type job struct {
		ID       string    `json:"id"`
		Progress *progress `json:"progress"`
	}
	check := func(t *testing.T, j job) {
		t.Helper()
		switch j.ID {
		case running.ID.String():
			if j.Progress == nil || j.Progress.DestinationID != "d-1" || j.Progress.PercentDone != 0.58 ||
				j.Progress.BytesDone != 2436 || j.Progress.SecondsRemaining != 41 || j.Progress.UpdatedAt == "" {
				t.Errorf("running job progress = %+v", j.Progress)
			}
		case done.ID.String():
			if j.Progress != nil {
				t.Errorf("finished job has progress %+v", j.Progress)
			}
		}
	}

	t.Run("list", func(t *testing.T) {
		resp := e.get(t, "/api/v1/jobs", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data struct {
			Items []job `json:"items"`
		}
		decodeData(t, resp, &data)
		if len(data.Items) != 2 {
			t.Fatalf("got %d jobs, want 2", len(data.Items))
		}
		for _, j := range data.Items {
			check(t, j)
		}
	})

	t.Run("detail", func(t *testing.T) {
		for _, id := range []string{running.ID.String(), done.ID.String()} {
			resp := e.get(t, "/api/v1/jobs/"+id, e.userToken(t))
			assertStatus(t, resp, http.StatusOK)
			var j job
			decodeData(t, resp, &j)
			check(t, j)
		}
	})
}
