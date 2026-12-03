package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

func TestUpdateLastPrune(t *testing.T) {
	gdb := newTestDB(t)
	destRepo := NewDestinationRepository(gdb)
	ctx := context.Background()

	dest := &db.Destination{Name: "d", Type: "local", Config: "{}", Enabled: true}
	if err := destRepo.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	jobID := uuid.Must(uuid.NewV7())
	at := time.Now().UTC().Truncate(time.Second)
	if err := destRepo.UpdateLastPrune(ctx, dest.ID, jobID, "succeeded", at); err != nil {
		t.Fatalf("UpdateLastPrune: %v", err)
	}

	got, err := destRepo.GetByID(ctx, dest.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.LastPruneStatus != "succeeded" || got.LastPruneJobID == nil || *got.LastPruneJobID != jobID ||
		got.LastPruneAt == nil || !got.LastPruneAt.Equal(at) {
		t.Errorf("last prune = %q, %v, %v; want succeeded, %v, %v", got.LastPruneStatus, got.LastPruneJobID, got.LastPruneAt, jobID, at)
	}
	// The check outcome is untouched.
	if got.LastCheckStatus != "" || got.LastCheckAt != nil {
		t.Errorf("last check = %q, %v; want unset", got.LastCheckStatus, got.LastCheckAt)
	}
	// A deleted destination is not an error.
	if err := destRepo.UpdateLastPrune(ctx, uuid.Must(uuid.NewV7()), jobID, "failed", at); err != nil {
		t.Errorf("UpdateLastPrune on a missing destination: %v", err)
	}
}
