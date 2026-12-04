package selfbackup

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestStatus_InterruptedRunIsFailing: a self-backup job marked interrupted
// (its agent disconnected or the server restarted) is never reported by an
// agent, so Status records it, and a cancelled or interrupted run counts as
// failing like a failed one.
func TestStatus_InterruptedRunIsFailing(t *testing.T) {
	e := newRetireEnv(t)
	ctx := context.Background()
	ended := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	ok := &db.Job{AgentID: uuid.New(), Type: JobType, Status: "succeeded", EndedAt: &ended}
	if err := e.jobs.Create(ctx, ok); err != nil {
		t.Fatal(err)
	}
	e.svc.RecordOutcome(ctx, ok.ID, "succeeded", "", ended)
	st, err := e.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Failing || st.LastStatus != "succeeded" {
		t.Fatalf("after a success: failing = %v, last = %q", st.Failing, st.LastStatus)
	}

	later := ended.Add(30 * time.Second)
	cut := &db.Job{AgentID: uuid.New(), Type: JobType, Status: "interrupted", Error: "agent disconnected", EndedAt: &later}
	if err := e.jobs.Create(ctx, cut); err != nil {
		t.Fatal(err)
	}
	// A job of another type never becomes the outcome.
	if err := e.jobs.Create(ctx, &db.Job{AgentID: uuid.New(), Type: "backup", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	st, err = e.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Failing || st.LastStatus != "interrupted" || st.LastJobID != cut.ID.String() || st.LastError != "agent disconnected" {
		t.Fatalf("after an interruption: failing = %v, outcome = %+v", st.Failing, st.Outcome)
	}
	if st.LastSuccessAt == nil || !st.LastSuccessAt.Equal(ended) {
		t.Errorf("last success = %v, want %v", st.LastSuccessAt, ended)
	}
	_, saved, err := LoadSettings(ctx, e.settings)
	if err != nil || saved.LastStatus != "interrupted" {
		t.Errorf("the interruption was not recorded: %+v, %v", saved, err)
	}

	for status, failing := range map[string]bool{"succeeded": false, "failed": true, "cancelled": true, "interrupted": true, "": false} {
		if got := (Outcome{LastStatus: status}).Failing(); got != failing {
			t.Errorf("Failing(%q) = %v, want %v", status, got, failing)
		}
	}
}
