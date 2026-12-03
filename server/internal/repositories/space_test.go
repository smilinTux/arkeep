package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestUpdateRepoSize_RecordsSizeHistory checks that each repository size
// report becomes a size sample, that reports less than an hour apart merge
// into the newest sample, and that SizeHistory filters by time.
func TestUpdateRepoSize_RecordsSizeHistory(t *testing.T) {
	gdb := newTestDB(t)
	dests := NewDestinationRepository(gdb)
	spaceRepo := NewSpaceRepository(gdb)
	ctx := context.Background()

	d := &db.Destination{Name: "nas", Type: "local", Config: "{}", Enabled: true}
	other := &db.Destination{Name: "usb", Type: "local", Config: "{}", Enabled: true}
	for _, dest := range []*db.Destination{d, other} {
		if err := dests.Create(ctx, dest); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC)
	reports := []struct {
		at   time.Time
		size int64
	}{
		{t0, 100},
		{t0.Add(20 * time.Minute), 110}, // merged into the first
		{t0.Add(2 * time.Hour), 150},
		{t0.Add(26 * time.Hour), 200},
	}
	for _, r := range reports {
		if err := dests.UpdateRepoSize(ctx, d.ID, r.size, r.at); err != nil {
			t.Fatal(err)
		}
	}
	if err := dests.UpdateRepoSize(ctx, other.ID, 999, t0); err != nil {
		t.Fatal(err)
	}

	got, err := spaceRepo.SizeHistory(ctx, d.ID, t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		at   time.Time
		size int64
	}{{t0.Add(20 * time.Minute), 110}, {t0.Add(2 * time.Hour), 150}, {t0.Add(26 * time.Hour), 200}}
	if len(got) != len(want) {
		t.Fatalf("got %d samples, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if !got[i].At.Equal(w.at) || got[i].SizeBytes != w.size {
			t.Errorf("sample %d = %+v, want %d at %v", i, got[i], w.size, w.at)
		}
	}

	recent, err := spaceRepo.SizeHistory(ctx, d.ID, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 {
		t.Errorf("samples since t0+1h = %+v, want 2", recent)
	}

	if err := dests.UpdateRepoSize(ctx, uuid.New(), 1, t0); err != ErrNotFound {
		t.Errorf("unknown destination: err = %v, want ErrNotFound", err)
	}
}

// TestSpaceRepository_Snapshots checks the snapshot rows the space figures
// read: names joined in, imported snapshots without a policy, and snapshots
// without a restic summary marked as such.
func TestSpaceRepository_Snapshots(t *testing.T) {
	gdb := newTestDB(t)
	ctx := context.Background()
	agent := &db.Agent{Name: "web-01", Status: "online"}
	if err := NewAgentRepository(gdb).Create(ctx, agent); err != nil {
		t.Fatal(err)
	}
	policy := &db.Policy{Name: "Web files", AgentID: agent.ID, Schedule: "@daily", Enabled: true, Sources: "[]", RepoPassword: "x"}
	if err := NewPolicyRepository(gdb).Create(ctx, policy); err != nil {
		t.Fatal(err)
	}
	dest := &db.Destination{Name: "nas", Type: "local", Config: "{}", Enabled: true}
	if err := NewDestinationRepository(gdb).Create(ctx, dest); err != nil {
		t.Fatal(err)
	}
	snaps := NewSnapshotRepository(gdb)
	t0 := time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC)
	end := t0.Add(time.Minute)
	for _, s := range []*db.Snapshot{
		{PolicyID: &policy.ID, DestinationID: dest.ID, SnapshotID: "b", SizeBytes: 40, SnapshotAt: t0.Add(time.Hour),
			SnapshotSummary: db.SnapshotSummary{BackupEnd: &end, TotalBytesProcessed: 1000, DataAdded: 90}},
		{DestinationID: dest.ID, SnapshotID: "a", SizeBytes: 0, SnapshotAt: t0, IsImported: true},
	} {
		if err := snaps.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	spaceRepo := NewSpaceRepository(gdb)
	byDest, err := spaceRepo.SnapshotsByDestination(ctx, dest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(byDest) != 2 {
		t.Fatalf("got %d snapshots, want 2", len(byDest))
	}
	imported, backup := byDest[0], byDest[1]
	if imported.PolicyID != "" || imported.HasSummary || !imported.At.Equal(t0) {
		t.Errorf("imported snapshot = %+v", imported)
	}
	if backup.PolicyID != policy.ID.String() || backup.PolicyName != "Web files" || backup.DestinationName != "nas" ||
		!backup.HasSummary || backup.LogicalBytes != 1000 || backup.DataAdded != 90 || backup.DataAddedPacked != 40 {
		t.Errorf("backup snapshot = %+v", backup)
	}

	byPolicy, err := spaceRepo.SnapshotsByPolicy(ctx, policy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(byPolicy) != 1 || byPolicy[0].DestinationID != dest.ID.String() {
		t.Errorf("policy snapshots = %+v", byPolicy)
	}
}
