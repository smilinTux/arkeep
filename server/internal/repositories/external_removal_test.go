package repositories

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestListStaleByDestination checks that the listing returns exactly the
// records DeleteStaleByDestination then deletes, oldest first.
func TestListStaleByDestination(t *testing.T) {
	f, destIDs := newSnapshotFixture(t, 2)
	ctx := context.Background()
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	cutoff := base.Add(10 * time.Hour)
	f.createSnapshot(t, destIDs[0], "kept", base)
	f.createSnapshot(t, destIDs[0], "gone-late", base.Add(2*time.Hour))
	f.createSnapshot(t, destIDs[0], "gone-early", base.Add(time.Hour))
	f.createSnapshot(t, destIDs[0], "after-cutoff", cutoff.Add(time.Hour))
	f.createSnapshot(t, destIDs[1], "other-destination", base)

	live := []string{"kept"}
	stale, err := f.repo.ListStaleByDestination(ctx, destIDs[0], live, cutoff)
	if err != nil {
		t.Fatalf("ListStaleByDestination: %v", err)
	}
	var got []string
	for _, s := range stale {
		got = append(got, s.SnapshotID)
	}
	if want := []string{"gone-early", "gone-late"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stale = %v, want %v", got, want)
	}

	n, err := f.repo.DeleteStaleByDestination(ctx, destIDs[0], live, cutoff)
	if err != nil || n != int64(len(stale)) {
		t.Fatalf("DeleteStaleByDestination = %d, %v; want %d", n, err, len(stale))
	}
	if after, err := f.repo.ListStaleByDestination(ctx, destIDs[0], live, cutoff); err != nil || len(after) != 0 {
		t.Errorf("stale after the delete = %v, %v; want none", after, err)
	}
}

// TestExternalRemovalColumns covers the destination columns of the external
// removal alert: the listing time only moves forward, an alert keeps its first
// time until cleared, Save on a stale copy changes none of them, and a
// repository reset forgets the listing time and the size.
func TestExternalRemovalColumns(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDestinationRepository(gdb)
	ctx := context.Background()

	dest := &db.Destination{Name: "nas", Type: "local", Config: `{"path":"/mnt/backup"}`, Enabled: true}
	if err := repo.Create(ctx, dest); err != nil {
		t.Fatalf("Create: %v", err)
	}
	load := func() *db.Destination {
		t.Helper()
		got, err := repo.GetByID(ctx, dest.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		return got
	}
	stale := load()

	t1 := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	if err := repo.SetSnapshotsListedAt(ctx, dest.ID, t1); err != nil {
		t.Fatalf("SetSnapshotsListedAt: %v", err)
	}
	if err := repo.SetSnapshotsListedAt(ctx, dest.ID, t1.Add(-time.Hour)); err != nil {
		t.Fatalf("SetSnapshotsListedAt (older): %v", err)
	}
	if got := load().SnapshotsListedAt; got == nil || !got.Equal(t1) {
		t.Fatalf("SnapshotsListedAt = %v, want %v (an older listing must not move it back)", got, t1)
	}

	raised := t1.Add(time.Hour)
	if changed, err := repo.SetExternalRemovalAt(ctx, dest.ID, &raised); err != nil || !changed {
		t.Fatalf("SetExternalRemovalAt = %v, %v; want a change", changed, err)
	}
	later := raised.Add(time.Hour)
	if changed, err := repo.SetExternalRemovalAt(ctx, dest.ID, &later); err != nil || changed {
		t.Fatalf("SetExternalRemovalAt again = %v, %v; want no change", changed, err)
	}
	if err := repo.SetExternalPruneExpected(ctx, dest.ID, true); err != nil {
		t.Fatalf("SetExternalPruneExpected: %v", err)
	}

	stale.Name = "renamed"
	if err := repo.Update(ctx, stale); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := load()
	if got.Name != "renamed" || got.SnapshotsListedAt == nil || got.ExternalRemovalAt == nil ||
		!got.ExternalRemovalAt.Equal(raised) || !got.ExternalPruneExpected {
		t.Fatalf("after Update from a stale copy: %q listed=%v alert=%v expected=%v; want the rename and the columns kept",
			got.Name, got.SnapshotsListedAt, got.ExternalRemovalAt, got.ExternalPruneExpected)
	}

	if changed, err := repo.SetExternalRemovalAt(ctx, dest.ID, nil); err != nil || !changed {
		t.Fatalf("clear = %v, %v; want a change", changed, err)
	}
	if changed, err := repo.SetExternalRemovalAt(ctx, dest.ID, nil); err != nil || changed {
		t.Fatalf("clear again = %v, %v; want no change", changed, err)
	}

	if err := repo.UpdateRepoSize(ctx, dest.ID, 1<<30, t1); err != nil {
		t.Fatalf("UpdateRepoSize: %v", err)
	}
	if err := repo.ResetRepoInitialized(ctx, dest.ID); err != nil {
		t.Fatalf("ResetRepoInitialized: %v", err)
	}
	if got := load(); got.SnapshotsListedAt != nil || got.RepoSizeBytes != 0 || got.RepoSizeUpdatedAt != nil {
		t.Errorf("after a reset: listed=%v size=%d sizeAt=%v; want all cleared",
			got.SnapshotsListedAt, got.RepoSizeBytes, got.RepoSizeUpdatedAt)
	}

	if err := repo.SetExternalPruneExpected(ctx, uuid.New(), true); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetExternalPruneExpected on an unknown destination = %v, want ErrNotFound", err)
	}
}

// TestRetentionTagsSweptSinceAndHasJobRunSince covers the queries that tell
// whether Arkeep itself removed snapshots from a destination after a time.
func TestRetentionTagsSweptSinceAndHasJobRunSince(t *testing.T) {
	gdb := newTestDB(t)
	ctx := context.Background()
	jobs := NewJobRepository(gdb)
	dests := NewDestinationRepository(gdb)

	agent := &db.Agent{Name: "a", Status: "online"}
	if err := NewAgentRepository(gdb).Create(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	var destIDs []uuid.UUID
	for _, name := range []string{"nas", "other"} {
		d := &db.Destination{Name: name, Type: "local", Config: `{"path":"/r"}`, Enabled: true}
		if err := dests.Create(ctx, d); err != nil {
			t.Fatalf("create destination: %v", err)
		}
		destIDs = append(destIDs, d.ID)
	}
	since := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	before, after := since.Add(-time.Hour), since.Add(time.Hour)

	// job creates a job of jobType on dest with the given status and end
	// time (nil: not ended), sweeping tags when it is a retention job.
	job := func(jobType string, dest uuid.UUID, status string, endedAt *time.Time, tags ...string) {
		t.Helper()
		j := &db.Job{AgentID: agent.ID, Type: jobType, Status: status, EndedAt: endedAt}
		if err := jobs.Create(ctx, j); err != nil {
			t.Fatalf("create job: %v", err)
		}
		if err := jobs.CreateDestination(ctx, &db.JobDestination{JobID: j.ID, DestinationID: dest, Status: "pending"}); err != nil {
			t.Fatalf("create job destination: %v", err)
		}
		for _, tag := range tags {
			if err := jobs.CreateRetentionTag(ctx, &db.JobRetentionTag{JobID: j.ID, DestinationID: dest, Tag: tag, Status: "succeeded"}); err != nil {
				t.Fatalf("create retention tag: %v", err)
			}
		}
	}
	job("retention", destIDs[0], "succeeded", &before, "policy:ended-before")
	job("retention", destIDs[0], "succeeded", &after, "policy:b", "policy:a")
	// A sweep that ended after since, but whose forget of these tags ended
	// before it: the listing at since already showed what it removed.
	j := &db.Job{AgentID: agent.ID, Type: "retention", Status: "succeeded", EndedAt: &after}
	if err := jobs.Create(ctx, j); err != nil {
		t.Fatalf("create job: %v", err)
	}
	for _, tc := range []struct {
		tag   string
		ended time.Time
	}{{"policy:forgot-before", before}, {"policy:forgot-after", after}} {
		ended := tc.ended
		if err := jobs.CreateRetentionTag(ctx, &db.JobRetentionTag{JobID: j.ID, DestinationID: destIDs[0], Tag: tc.tag,
			Status: "succeeded", EndedAt: &ended}); err != nil {
			t.Fatalf("create retention tag: %v", err)
		}
	}
	job("retention", destIDs[0], "running", nil, "policy:a", "policy:running")
	job("retention", destIDs[1], "succeeded", &after, "policy:other-destination")
	job("repair", destIDs[1], "succeeded", &before)
	job("repair", destIDs[1], "waiting", nil)

	tags, err := jobs.RetentionTagsSweptSince(ctx, destIDs[0], since)
	if err != nil {
		t.Fatalf("RetentionTagsSweptSince: %v", err)
	}
	if want := []string{"policy:a", "policy:b", "policy:forgot-after", "policy:running"}; !reflect.DeepEqual(tags, want) {
		t.Errorf("RetentionTagsSweptSince = %v, want %v", tags, want)
	}

	for _, tc := range []struct {
		jobType string
		dest    uuid.UUID
		want    bool
	}{
		{"retention", destIDs[0], true},
		{"repair", destIDs[0], false},
		// The repair that ran ended before since, and the one after it has
		// not started.
		{"repair", destIDs[1], false},
	} {
		got, err := jobs.HasJobRunSince(ctx, tc.jobType, tc.dest, since)
		if err != nil || got != tc.want {
			t.Errorf("HasJobRunSince(%s, %s) = %v, %v; want %v", tc.jobType, tc.dest, got, err, tc.want)
		}
	}
}
