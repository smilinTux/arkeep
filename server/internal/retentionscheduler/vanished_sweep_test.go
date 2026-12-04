package retentionscheduler

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/vanished"
)

// countingNotifier counts the external removal alerts.
type countingNotifier struct {
	vanished, shrunk int
}

func (n *countingNotifier) NotifySnapshotsVanished(context.Context, notification.SnapshotsVanished) error {
	n.vanished++
	return nil
}

func (n *countingNotifier) NotifyRepositoryShrunk(context.Context, notification.RepositoryShrunk) error {
	n.shrunk++
	return nil
}

// TestScheduledSweepIsNotARemovalOutsideArkeep reproduces a false alert seen
// on a live server: a policy made two backups on the same day, the
// destination keeps one daily snapshot, and its scheduled retention sweep
// forgot the older one. The reconcile the agent sends before the sweep job
// ends evicted that record, and the watcher reported it as removed outside
// Arkeep and held retention: the record of a backup stores no restic tags, so
// the sweep of its policy tag did not explain it.
func TestScheduledSweepIsNotARemovalOutsideArkeep(t *testing.T) {
	ctx := context.Background()
	e, _, dest := heldEnv(t)
	dest.RetentionDaily = 1
	if err := e.dests.Update(ctx, dest); err != nil {
		t.Fatalf("update destination: %v", err)
	}
	policies, err := e.dests.ListPoliciesByDestination(ctx, dest.ID)
	if err != nil || len(policies) != 1 {
		t.Fatalf("ListPoliciesByDestination = %d, %v", len(policies), err)
	}
	policyID := policies[0].ID

	notifier := &countingNotifier{}
	w := vanished.NewWatcher(e.dests, e.jobs, e.audit, notifier, zap.NewNop())
	snaps := w.Snapshots(e.snaps)

	// Two backups of the policy on the same day, recorded as the gRPC server
	// records a backup: its policy and job, no restic tags, no host.
	// Yesterday, so both are in the past at any time of day.
	day := time.Now().UTC().Add(-24 * time.Hour).Truncate(24 * time.Hour)
	for _, s := range []struct {
		id string
		at time.Time
	}{{"older0000000000a", day.Add(6 * time.Hour)}, {"newer0000000000b", day.Add(8 * time.Hour)}} {
		if err := e.snaps.Create(ctx, &db.Snapshot{
			DestinationID: dest.ID, PolicyID: &policyID, SnapshotID: s.id, SnapshotAt: s.at, Tags: "[]", Sources: `["/data"]`,
		}); err != nil {
			t.Fatalf("create snapshot %s: %v", s.id, err)
		}
	}
	// The reconcile after the second backup: both are in the repository.
	if _, err := snaps.DeleteStaleByDestination(ctx, dest.ID, []string{"older0000000000a", "newer0000000000b"}, time.Now().UTC()); err != nil {
		t.Fatalf("baseline reconcile: %v", err)
	}

	// The scheduled tick reloads the destination and dispatches the sweep
	// (keep-daily 1); the agent forgets the older snapshot and reports its
	// listing while the job still runs.
	s := e.newScheduler(t)
	current, err := e.dests.GetByID(ctx, dest.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if _, err := s.runJob(ctx, current); err != nil {
		t.Fatalf("scheduled sweep: %v", err)
	}
	if active, err := e.jobs.HasActiveJobOfType(ctx, "retention", dest.ID); err != nil || !active {
		t.Fatalf("no retention sweep dispatched by the tick: active=%v err=%v", active, err)
	}
	time.Sleep(10 * time.Millisecond) // the listing is taken after the dispatch
	n, err := snaps.DeleteStaleByDestination(ctx, dest.ID, []string{"newer0000000000b"}, time.Now().UTC())
	if err != nil {
		t.Fatalf("sweep reconcile: %v", err)
	}
	if n != 1 {
		t.Fatalf("evicted = %d, want the older snapshot", n)
	}

	if notifier.vanished != 0 {
		t.Errorf("snapshots vanished alerts = %d, want none: Arkeep's own sweep forgot the snapshot", notifier.vanished)
	}
	got, err := e.dests.GetByID(ctx, dest.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ExternalRemovalAt != nil {
		t.Errorf("ExternalRemovalAt = %v, want nil: retention must not be held", got.ExternalRemovalAt)
	}
}
