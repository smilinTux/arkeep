package vanished

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/prunescheduler"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// TestJobTypePruneIsThePruneScheduler keeps the local job type in step with
// the scheduler that writes it (a local constant avoids importing the
// scheduler into the watcher).
func TestJobTypePruneIsThePruneScheduler(t *testing.T) {
	if jobTypePrune != prunescheduler.JobType {
		t.Fatalf("jobTypePrune = %q, prunescheduler.JobType = %q", jobTypePrune, prunescheduler.JobType)
	}
}

// TestRepositorySweepRemovalsAreArkeeps checks that the snapshots forgotten by
// a repository-wide retention sweep (issue #559) raise no alert, whatever
// their policy tag, as long as they are within the destination's host and tag
// filters.
func TestRepositorySweepRemovalsAreArkeeps(t *testing.T) {
	prev := t0.Add(10 * time.Hour)
	afterPrev := prev.Add(time.Hour)
	label := retention.RepositorySweep{GroupBy: retention.GroupByHostPathsTags}.Label()
	tests := []struct {
		name      string
		hosts     string // RetentionHosts of the destination (JSON)
		tags      string // RetentionTags of the destination (JSON)
		host      string // host of the evicted snapshot
		snapTags  []string
		sweep     bool
		wantAlert bool
	}{
		{name: "an imported snapshot, no filters", host: "laptop", sweep: true},
		{name: "an imported snapshot without a sweep", host: "laptop", wantAlert: true},
		{name: "within the host filter", hosts: `["web"]`, host: "web", sweep: true},
		{name: "outside the host filter", hosts: `["web"]`, host: "db", sweep: true, wantAlert: true},
		{name: "carrying a filter tag", tags: `["daily","weekly"]`, host: "web", snapTags: []string{"weekly"}, sweep: true},
		{name: "carrying no filter tag", tags: `["daily"]`, host: "web", snapTags: []string{"manual"}, sweep: true, wantAlert: true},
		{name: "filters that cannot be decoded", hosts: `not json`, host: "db", sweep: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, func(d *db.Destination) {
				d.RetentionScope = retention.ScopeRepository
				d.RetentionGroupBy = retention.GroupByHostPathsTags
				d.RetentionHosts = tt.hosts
				d.RetentionTags = tt.tags
			})
			e.snapshot(t, "kept", t0, e.tag)
			e.hostSnapshot(t, "0123456789abcdef", t0.Add(time.Hour), tt.host, tt.snapTags...)
			e.reconcile(t, prev, "kept", "0123456789abcdef") // the baseline
			if tt.sweep {
				// The sweep of a destination with no policy attached has only
				// its repository-wide row.
				e.job(t, "retention", &afterPrev, label)
			}

			if n := e.reconcile(t, prev.Add(2*time.Hour), "kept"); n != 1 {
				t.Fatalf("evicted = %d, want 1", n)
			}
			if got := len(e.notifier.vanished) > 0; got != tt.wantAlert {
				t.Fatalf("alerted = %v, want %v", got, tt.wantAlert)
			}
			if got := e.load(t).ExternalRemovalAt != nil; got != tt.wantAlert {
				t.Errorf("ExternalRemovalAt set = %v, want %v", got, tt.wantAlert)
			}
		})
	}
}

// TestRepositorySweepCoversBackupRecords checks the records of snapshots made
// by Arkeep backups, which store their policy but no restic tags and no host,
// against the filters of a repository-wide sweep. Only the repository-wide
// row is swept, as for a policy detached from the destination.
func TestRepositorySweepCoversBackupRecords(t *testing.T) {
	prev := t0.Add(10 * time.Hour)
	afterPrev := prev.Add(time.Hour)
	label := retention.RepositorySweep{GroupBy: retention.GroupByHostPaths}.Label()
	tests := []struct {
		name      string
		hosts     string
		tags      func(e *env) string
		wantAlert bool
	}{
		{name: "no filters"},
		{name: "a host filter, the record has no host", hosts: `["web"]`},
		{name: "its policy tag in the tag filter", tags: func(e *env) string { return `["` + e.tag + `"]` }},
		{name: "another tag in the tag filter", tags: func(*env) string { return `["daily"]` }, wantAlert: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, func(d *db.Destination) {
				d.RetentionScope = retention.ScopeRepository
				d.RetentionGroupBy = retention.GroupByHostPaths
				d.RetentionHosts = tt.hosts
			})
			if tt.tags != nil {
				e.dest.RetentionTags = tt.tags(e)
				if err := e.dests.Update(context.Background(), e.dest); err != nil {
					t.Fatalf("update destination: %v", err)
				}
			}
			e.backupSnapshot(t, "older", t0)
			e.backupSnapshot(t, "newer", t0.Add(time.Hour))
			e.reconcile(t, prev, "older", "newer") // the baseline
			e.job(t, "retention", &afterPrev, label)

			if n := e.reconcile(t, prev.Add(2*time.Hour), "newer"); n != 1 {
				t.Fatalf("evicted = %d, want 1", n)
			}
			if got := len(e.notifier.vanished) > 0; got != tt.wantAlert {
				t.Fatalf("alerted = %v, want %v", got, tt.wantAlert)
			}
		})
	}
}

// TestPruneExplainsASizeDrop checks that a scheduled prune, which frees the
// space of the snapshots a sweep forgot, explains a sharp size drop.
func TestPruneExplainsASizeDrop(t *testing.T) {
	const gib = int64(1) << 30
	measured := t0.Add(10 * time.Hour)
	afterMeasure := measured.Add(time.Hour)
	for _, tc := range []struct {
		name      string
		jobType   string
		wantAlert bool
	}{
		{"a prune ran", prunescheduler.JobType, false},
		{"only a backup ran", "backup", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, nil)
			ctx := context.Background()
			e.reconcile(t, t0)
			watched := e.w.Destinations(e.dests)
			if err := watched.UpdateRepoSize(ctx, e.dest.ID, gib, measured); err != nil {
				t.Fatalf("UpdateRepoSize: %v", err)
			}
			e.job(t, tc.jobType, &afterMeasure)
			if err := watched.UpdateRepoSize(ctx, e.dest.ID, gib/2, measured.Add(2*time.Hour)); err != nil {
				t.Fatalf("UpdateRepoSize: %v", err)
			}
			if got := len(e.notifier.shrunk) > 0; got != tc.wantAlert {
				t.Fatalf("alerted = %v, want %v", got, tc.wantAlert)
			}
		})
	}
}

// hostSnapshot records a snapshot of host taken at at with the given tags.
func (e *env) hostSnapshot(t *testing.T, id string, at time.Time, host string, tags ...string) {
	t.Helper()
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, _ := json.Marshal(tags)
	if err := e.snapshots.Create(context.Background(), &db.Snapshot{
		DestinationID: e.dest.ID, SnapshotID: id, SnapshotAt: at, Hostname: host, Tags: string(tagsJSON), Sources: "[]",
	}); err != nil {
		t.Fatalf("create snapshot %s: %v", id, err)
	}
}
