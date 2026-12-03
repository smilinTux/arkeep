package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

func TestSetProbeResult(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDestinationRepository(gdb)
	ctx := context.Background()

	d := &db.Destination{Name: "s3", Type: "s3", Config: "{}", Enabled: true}
	if err := repo.Create(ctx, d); err != nil {
		t.Fatalf("Create: %v", err)
	}
	created, err := repo.GetByID(ctx, d.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if created.ProbeResults != "" {
		t.Errorf("new destination ProbeResults = %q, want empty", created.ProbeResults)
	}
	time.Sleep(10 * time.Millisecond)

	if err := repo.SetProbeResult(ctx, d.ID, "backup", []byte(`{"n":1}`)); err != nil {
		t.Fatalf("SetProbeResult backup: %v", err)
	}
	if err := repo.SetProbeResult(ctx, d.ID, "maintenance", []byte(`{"n":2}`)); err != nil {
		t.Fatalf("SetProbeResult maintenance: %v", err)
	}
	if err := repo.SetProbeResult(ctx, d.ID, "backup", []byte(`{"n":3}`)); err != nil {
		t.Fatalf("SetProbeResult backup again: %v", err)
	}

	got, err := repo.GetByID(ctx, d.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	var results map[string]struct{ N int }
	if err := json.Unmarshal([]byte(got.ProbeResults), &results); err != nil {
		t.Fatalf("ProbeResults %q: %v", got.ProbeResults, err)
	}
	if results["backup"].N != 3 || results["maintenance"].N != 2 || len(results) != 2 {
		t.Errorf("ProbeResults = %s, want backup 3 and maintenance 2", got.ProbeResults)
	}
	if !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("UpdatedAt moved from %v to %v: a probe is not an edit", created.UpdatedAt, got.UpdatedAt)
	}

	// A destination update keeps the stored probes.
	got.Name = "renamed"
	if err := repo.Update(ctx, got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if after, _ := repo.GetByID(ctx, d.ID); after.ProbeResults != got.ProbeResults {
		t.Errorf("Update changed ProbeResults to %q", after.ProbeResults)
	}

	if err := repo.SetProbeResult(ctx, uuid.New(), "backup", []byte(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown destination: err = %v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, d.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := repo.SetProbeResult(ctx, d.ID, "backup", []byte(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted destination: err = %v, want ErrNotFound", err)
	}
}
