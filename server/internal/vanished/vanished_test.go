package vanished

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// fakeNotifier records the alerts sent.
type fakeNotifier struct {
	vanished []notification.SnapshotsVanished
	shrunk   []notification.RepositoryShrunk
}

func (f *fakeNotifier) NotifySnapshotsVanished(_ context.Context, v notification.SnapshotsVanished) error {
	f.vanished = append(f.vanished, v)
	return nil
}

func (f *fakeNotifier) NotifyRepositoryShrunk(_ context.Context, r notification.RepositoryShrunk) error {
	f.shrunk = append(f.shrunk, r)
	return nil
}

// env is a destination with one policy, on real repositories, watched by a
// Watcher whose alerts go to notifier.
type env struct {
	dests     repositories.DestinationRepository
	jobs      repositories.JobRepository
	snapshots repositories.SnapshotRepository
	audit     repositories.AuditRepository
	notifier  *fakeNotifier
	w         *Watcher
	agent     *db.Agent
	dest      *db.Destination
	policyID  uuid.UUID
	tag       string // the restic tag of the policy's snapshots
}

func newEnv(t *testing.T, mutate func(*db.Destination)) *env {
	t.Helper()
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb := dbtest.New(t)
	ctx := context.Background()
	e := &env{
		dests:     repositories.NewDestinationRepository(gdb),
		jobs:      repositories.NewJobRepository(gdb),
		snapshots: repositories.NewSnapshotRepository(gdb),
		audit:     repositories.NewAuditRepository(gdb),
		notifier:  &fakeNotifier{},
	}
	e.w = NewWatcher(e.dests, e.jobs, e.audit, e.notifier, zap.NewNop())

	e.agent = &db.Agent{Name: "agent", Status: "online"}
	if err := repositories.NewAgentRepository(gdb).Create(ctx, e.agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	policy := &db.Policy{Name: "nightly", AgentID: e.agent.ID, Schedule: "@daily", Sources: `["/data"]`}
	if err := repositories.NewPolicyRepository(gdb).Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	e.policyID = policy.ID
	e.tag = "policy:" + policy.ID.String()
	e.dest = &db.Destination{Name: "nas", Type: "local", Config: `{"path":"/r"}`, Enabled: true,
		RetentionEnabled: true, RetentionDaily: 7, RetentionSchedule: "0 4 * * *"}
	if mutate != nil {
		mutate(e.dest)
	}
	if err := e.dests.Create(ctx, e.dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	return e
}

// snapshot records a snapshot taken at at with the given restic tags.
func (e *env) snapshot(t *testing.T, id string, at time.Time, tags ...string) {
	t.Helper()
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, _ := json.Marshal(tags)
	if err := e.snapshots.Create(context.Background(), &db.Snapshot{
		DestinationID: e.dest.ID, SnapshotID: id, SnapshotAt: at, Tags: string(tagsJSON), Sources: "[]",
	}); err != nil {
		t.Fatalf("create snapshot %s: %v", id, err)
	}
}

// backupSnapshot records a snapshot made by a backup run of the env's policy,
// as the gRPC server's createSnapshotRecord writes it: with its policy and no
// restic tags.
func (e *env) backupSnapshot(t *testing.T, id string, at time.Time) {
	t.Helper()
	if err := e.snapshots.Create(context.Background(), &db.Snapshot{
		DestinationID: e.dest.ID, PolicyID: &e.policyID, SnapshotID: id, SnapshotAt: at, Tags: "[]", Sources: `["/data"]`,
	}); err != nil {
		t.Fatalf("create snapshot %s: %v", id, err)
	}
}

// reconcile evicts the records missing from live through the watched
// repository, as ReportSnapshotReconcile and the snapshot sync do.
func (e *env) reconcile(t *testing.T, at time.Time, live ...string) int64 {
	t.Helper()
	n, err := e.w.Snapshots(e.snapshots).DeleteStaleByDestination(context.Background(), e.dest.ID, live, at)
	if err != nil {
		t.Fatalf("DeleteStaleByDestination: %v", err)
	}
	return n
}

// job records a job of jobType on the destination that ended at endedAt (nil:
// still running), sweeping tags.
func (e *env) job(t *testing.T, jobType string, endedAt *time.Time, tags ...string) {
	t.Helper()
	ctx := context.Background()
	status := "succeeded"
	if endedAt == nil {
		status = "running"
	}
	j := &db.Job{AgentID: e.agent.ID, Type: jobType, Status: status, EndedAt: endedAt}
	if err := e.jobs.Create(ctx, j); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := e.jobs.CreateDestination(ctx, &db.JobDestination{JobID: j.ID, DestinationID: e.dest.ID, Status: status}); err != nil {
		t.Fatalf("create job destination: %v", err)
	}
	for _, tag := range tags {
		if err := e.jobs.CreateRetentionTag(ctx, &db.JobRetentionTag{JobID: j.ID, DestinationID: e.dest.ID, Tag: tag, Status: status}); err != nil {
			t.Fatalf("create retention tag: %v", err)
		}
	}
}

func (e *env) load(t *testing.T) *db.Destination {
	t.Helper()
	d, err := e.dests.GetByID(context.Background(), e.dest.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return d
}

func (e *env) auditActions(t *testing.T) []db.AuditLog {
	t.Helper()
	logs, _, err := e.audit.List(context.Background(), repositories.AuditFilter{}, repositories.ListOptions{Limit: 50})
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	return logs
}

var t0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func TestFirstListingOnlySetsTheBaseline(t *testing.T) {
	e := newEnv(t, nil)
	e.snapshot(t, "old", t0)
	listedAt := t0.Add(time.Hour)

	if n := e.reconcile(t, listedAt, "other"); n != 1 {
		t.Fatalf("evicted = %d, want 1", n)
	}
	if len(e.notifier.vanished) != 0 {
		t.Errorf("alerts = %+v, want none on the first listing", e.notifier.vanished)
	}
	d := e.load(t)
	if d.SnapshotsListedAt == nil || !d.SnapshotsListedAt.Equal(listedAt) {
		t.Errorf("SnapshotsListedAt = %v, want %v", d.SnapshotsListedAt, listedAt)
	}
	if d.ExternalRemovalAt != nil {
		t.Errorf("ExternalRemovalAt = %v, want nil", d.ExternalRemovalAt)
	}
}

func TestEvictionsAreJudgedAgainstArkeepSweeps(t *testing.T) {
	prev := t0.Add(10 * time.Hour)
	afterPrev, beforePrev := prev.Add(time.Hour), prev.Add(-time.Hour)
	tests := []struct {
		name string
		// setup adds the jobs; tags of the evicted snapshot.
		setup     func(t *testing.T, e *env)
		tags      func(e *env) []string
		wantAlert bool
	}{
		{
			name:      "no sweep since the previous listing",
			setup:     func(t *testing.T, e *env) {},
			tags:      func(e *env) []string { return []string{e.tag} },
			wantAlert: true,
		},
		{
			name:      "a sweep of its tag since the previous listing",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", &afterPrev, e.tag) },
			tags:      func(e *env) []string { return []string{e.tag} },
			wantAlert: false,
		},
		{
			name:      "a sweep still running (its own reconcile)",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", nil, e.tag) },
			tags:      func(e *env) []string { return []string{e.tag} },
			wantAlert: false,
		},
		{
			name:      "a sweep that ended before the previous listing",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", &beforePrev, e.tag) },
			tags:      func(e *env) []string { return []string{e.tag} },
			wantAlert: true,
		},
		{
			name:      "a sweep of another tag",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", &afterPrev, "policy:other") },
			tags:      func(e *env) []string { return []string{e.tag} },
			wantAlert: true,
		},
		{
			name:      "an imported snapshot without tags",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", &afterPrev, e.tag) },
			tags:      func(e *env) []string { return nil },
			wantAlert: true,
		},
		{
			name:      "a repair since the previous listing",
			setup:     func(t *testing.T, e *env) { e.job(t, "repair", &afterPrev) },
			tags:      func(e *env) []string { return nil },
			wantAlert: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil)
			e.snapshot(t, "kept", t0, e.tag)
			e.snapshot(t, "0123456789abcdef", t0.Add(time.Hour), tt.tags(e)...)
			e.reconcile(t, prev, "kept", "0123456789abcdef") // the baseline
			tt.setup(t, e)

			if n := e.reconcile(t, prev.Add(2*time.Hour), "kept"); n != 1 {
				t.Fatalf("evicted = %d, want 1", n)
			}
			if got := len(e.notifier.vanished) > 0; got != tt.wantAlert {
				t.Fatalf("alerted = %v, want %v", got, tt.wantAlert)
			}
			if got := e.load(t).ExternalRemovalAt != nil; got != tt.wantAlert {
				t.Errorf("ExternalRemovalAt set = %v, want %v", got, tt.wantAlert)
			}
			if !tt.wantAlert {
				return
			}
			v := e.notifier.vanished[0]
			if v.Destination.ID != e.dest.ID || v.Destination.Name != "nas" || !v.Destination.RetentionHeld {
				t.Errorf("alert destination = %+v, want nas with retention held", v.Destination)
			}
			if len(v.Snapshots) != 1 || v.Snapshots[0].ID != "0123456789abcdef" || !v.Snapshots[0].SnapshotAt.Equal(t0.Add(time.Hour)) {
				t.Errorf("alert snapshots = %+v, want the evicted one", v.Snapshots)
			}
			logs := e.auditActions(t)
			if len(logs) != 1 || logs[0].Action != ActionSnapshotsVanished || logs[0].UserEmail != AuditActor ||
				logs[0].UserID != uuid.Nil || logs[0].ResourceID != e.dest.ID.String() {
				t.Fatalf("audit = %+v, want one %s entry by %s", logs, ActionSnapshotsVanished, AuditActor)
			}
			var details struct {
				Count       int      `json:"count"`
				SnapshotIDs []string `json:"snapshot_ids"`
				Held        bool     `json:"retention_held"`
			}
			if err := json.Unmarshal([]byte(logs[0].Details), &details); err != nil {
				t.Fatalf("audit details: %v", err)
			}
			if details.Count != 1 || !reflect.DeepEqual(details.SnapshotIDs, []string{"0123456789abcdef"}) || !details.Held {
				t.Errorf("audit details = %+v", details)
			}
		})
	}
}

// TestRemovalAfterTheSweepListingIsReported: a sweep lists the repository
// after its forget, and that listing explains what the sweep removed. A
// snapshot that the sweep kept and that is removed outside Arkeep right
// after, before the sweep job itself has ended, is reported by the next
// listing (a snapshot sync).
func TestRemovalAfterTheSweepListingIsReported(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil)
	e.backupSnapshot(t, "forgotten", t0)
	e.backupSnapshot(t, "kept", t0.Add(time.Hour))
	e.backupSnapshot(t, "newest", t0.Add(2*time.Hour))
	baseline := t0.Add(10 * time.Hour)
	e.reconcile(t, baseline, "forgotten", "kept", "newest")

	// The sweep: its forget of the policy tag ends, it lists the repository
	// (the reconcile of the same job), and only then does the job end.
	sweepStart := baseline.Add(time.Hour)
	forgetEnd := sweepStart.Add(time.Minute)
	sweepListing := forgetEnd.Add(time.Minute)
	jobEnd := sweepListing.Add(time.Minute)
	j := &db.Job{AgentID: e.agent.ID, Type: "retention", Status: "running", StartedAt: &sweepStart}
	if err := e.jobs.Create(ctx, j); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := e.jobs.CreateRetentionTag(ctx, &db.JobRetentionTag{JobID: j.ID, DestinationID: e.dest.ID, Tag: e.tag}); err != nil {
		t.Fatalf("create retention tag: %v", err)
	}
	if err := e.jobs.UpdateRetentionTagStatus(ctx, j.ID, e.dest.ID, e.tag, "succeeded", &sweepStart, &forgetEnd, ""); err != nil {
		t.Fatalf("UpdateRetentionTagStatus: %v", err)
	}
	if n := e.reconcile(t, sweepListing, "kept", "newest"); n != 1 {
		t.Fatalf("sweep reconcile evicted %d, want 1", n)
	}
	if len(e.notifier.vanished) != 0 {
		t.Fatalf("the sweep's own removal alerted: %+v", e.notifier.vanished)
	}
	j.Status, j.EndedAt = "succeeded", &jobEnd
	if err := e.jobs.Update(ctx, j); err != nil {
		t.Fatalf("end job: %v", err)
	}

	// restic forget kept, outside Arkeep, then a snapshot sync.
	if n := e.reconcile(t, jobEnd.Add(time.Hour), "newest"); n != 1 {
		t.Fatalf("sync evicted %d, want 1", n)
	}
	if len(e.notifier.vanished) != 1 {
		t.Fatalf("alerts = %d, want 1 for the snapshot removed after the sweep", len(e.notifier.vanished))
	}
	if got := e.notifier.vanished[0].Snapshots; len(got) != 1 || got[0].ID != "kept" {
		t.Errorf("alert snapshots = %+v, want kept", got)
	}
	if e.load(t).ExternalRemovalAt == nil {
		t.Error("ExternalRemovalAt not set")
	}
}

// TestBackupRecordsAreJudgedByTheirPolicy: the record of a snapshot made by
// an Arkeep backup stores no restic tags, only its policy. A sweep of that
// policy explains its eviction, as it does for a tagged record; without one
// it is still a removal outside Arkeep.
func TestBackupRecordsAreJudgedByTheirPolicy(t *testing.T) {
	prev := t0.Add(10 * time.Hour)
	afterPrev := prev.Add(time.Hour)
	tests := []struct {
		name      string
		setup     func(t *testing.T, e *env)
		wantAlert bool
	}{
		{name: "a sweep of its policy", setup: func(t *testing.T, e *env) { e.job(t, "retention", &afterPrev, e.tag) }},
		{name: "a sweep of its policy still running", setup: func(t *testing.T, e *env) { e.job(t, "retention", nil, e.tag) }},
		{name: "no sweep", setup: func(t *testing.T, e *env) {}, wantAlert: true},
		{
			name:      "a sweep of another policy",
			setup:     func(t *testing.T, e *env) { e.job(t, "retention", &afterPrev, "policy:"+uuid.NewString()) },
			wantAlert: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil)
			e.backupSnapshot(t, "older", t0)
			e.backupSnapshot(t, "newer", t0.Add(time.Hour))
			e.reconcile(t, prev, "older", "newer") // the baseline
			tt.setup(t, e)

			if n := e.reconcile(t, prev.Add(2*time.Hour), "newer"); n != 1 {
				t.Fatalf("evicted = %d, want 1", n)
			}
			if got := len(e.notifier.vanished) > 0; got != tt.wantAlert {
				t.Fatalf("alerted = %v (%+v), want %v", got, e.notifier.vanished, tt.wantAlert)
			}
			if got := e.load(t).ExternalRemovalAt != nil; got != tt.wantAlert {
				t.Errorf("ExternalRemovalAt set = %v, want %v", got, tt.wantAlert)
			}
		})
	}
}

func TestRecordTags(t *testing.T) {
	policyID := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	tests := []struct {
		name string
		snap db.Snapshot
		want []string
	}{
		{name: "backup record", snap: db.Snapshot{PolicyID: &policyID, Tags: "[]"}, want: []string{"policy:" + policyID.String()}},
		{name: "imported record", snap: db.Snapshot{Tags: `["a","b"]`}, want: []string{"a", "b"}},
		{name: "both", snap: db.Snapshot{PolicyID: &policyID, Tags: `["a"]`}, want: []string{"a", "policy:" + policyID.String()}},
		{name: "undecodable tags", snap: db.Snapshot{PolicyID: &policyID, Tags: "{"}, want: []string{"policy:" + policyID.String()}},
		{name: "nothing", snap: db.Snapshot{Tags: ""}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recordTags(tt.snap); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("recordTags = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAlertKeepsItsFirstTimeAndOnlyUnexplainedSnapshotsAreReported(t *testing.T) {
	e := newEnv(t, nil)
	first := t0.Add(48 * time.Hour)
	e.w.now = func() time.Time { return first }
	prev := t0.Add(10 * time.Hour)
	e.snapshot(t, "swept", t0, e.tag)
	e.snapshot(t, "foreign-1", t0.Add(time.Hour))
	e.snapshot(t, "foreign-2", t0.Add(2*time.Hour))
	e.reconcile(t, prev, "swept", "foreign-1", "foreign-2")
	after := prev.Add(time.Hour)
	e.job(t, "retention", &after, e.tag)

	e.reconcile(t, prev.Add(2*time.Hour), "foreign-2")
	if len(e.notifier.vanished) != 1 {
		t.Fatalf("alerts = %d, want 1", len(e.notifier.vanished))
	}
	var ids []string
	for _, s := range e.notifier.vanished[0].Snapshots {
		ids = append(ids, s.ID)
	}
	if !reflect.DeepEqual(ids, []string{"foreign-1"}) {
		t.Errorf("reported = %v, want only the snapshot no sweep explains", ids)
	}

	// A second removal while the alert is still open is reported too, and
	// the alert keeps its first time.
	e.w.now = func() time.Time { return first.Add(time.Hour) }
	e.reconcile(t, prev.Add(3*time.Hour))
	if len(e.notifier.vanished) != 2 {
		t.Fatalf("alerts = %d, want 2", len(e.notifier.vanished))
	}
	if got := e.load(t).ExternalRemovalAt; got == nil || !got.Equal(first) {
		t.Errorf("ExternalRemovalAt = %v, want the first alert time %v", got, first)
	}
}

func TestNotWatchedWhenExternalPruneIsExpected(t *testing.T) {
	e := newEnv(t, nil)
	if err := e.dests.SetExternalPruneExpected(context.Background(), e.dest.ID, true); err != nil {
		t.Fatalf("SetExternalPruneExpected: %v", err)
	}
	e.snapshot(t, "a", t0)
	e.reconcile(t, t0.Add(time.Hour), "a")
	e.reconcile(t, t0.Add(2*time.Hour))
	if len(e.notifier.vanished) != 0 || e.load(t).ExternalRemovalAt != nil {
		t.Errorf("alerts = %+v, want none on a destination pruned outside Arkeep on purpose", e.notifier.vanished)
	}
}

func TestAppendOnlyAlertDoesNotClaimAHold(t *testing.T) {
	e := newEnv(t, func(d *db.Destination) {
		d.RetentionEnabled = false
		d.AppendOnly = true
	})
	e.snapshot(t, "a", t0)
	e.reconcile(t, t0.Add(time.Hour), "a")
	e.reconcile(t, t0.Add(2*time.Hour))
	if len(e.notifier.vanished) != 1 {
		t.Fatalf("alerts = %d, want 1: an append-only repository should never lose snapshots", len(e.notifier.vanished))
	}
	if e.notifier.vanished[0].Destination.RetentionHeld {
		t.Error("RetentionHeld = true on a destination without retention sweeps")
	}
}

func TestRepositorySizeDrops(t *testing.T) {
	const gib = int64(1) << 30
	measured := t0.Add(10 * time.Hour)
	afterMeasure, beforeMeasure := measured.Add(time.Hour), measured.Add(-time.Hour)
	tests := []struct {
		name      string
		listed    bool // a listing happened before: the destination is watched
		setup     func(t *testing.T, e *env)
		newSize   int64
		wantAlert bool
	}{
		{name: "sharp drop", listed: true, newSize: gib / 2, wantAlert: true},
		{name: "drop within the threshold", listed: true, newSize: gib * 85 / 100},
		{name: "growth", listed: true, newSize: 2 * gib},
		{name: "not listed yet", listed: false, newSize: gib / 2},
		{
			name: "a retention sweep ran", listed: true, newSize: gib / 2,
			setup: func(t *testing.T, e *env) { e.job(t, "retention", &afterMeasure, e.tag) },
		},
		{
			name: "a repair ran", listed: true, newSize: gib / 2,
			setup: func(t *testing.T, e *env) { e.job(t, "repair", nil) },
		},
		{
			name: "the sweep ended before the previous measurement", listed: true, newSize: gib / 2, wantAlert: true,
			setup: func(t *testing.T, e *env) { e.job(t, "retention", &beforeMeasure, e.tag) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil)
			ctx := context.Background()
			if tt.listed {
				e.reconcile(t, t0)
			}
			watched := e.w.Destinations(e.dests)
			if err := watched.UpdateRepoSize(ctx, e.dest.ID, gib, measured); err != nil {
				t.Fatalf("UpdateRepoSize: %v", err)
			}
			if tt.setup != nil {
				tt.setup(t, e)
			}
			if err := watched.UpdateRepoSize(ctx, e.dest.ID, tt.newSize, measured.Add(2*time.Hour)); err != nil {
				t.Fatalf("UpdateRepoSize: %v", err)
			}
			if got := e.load(t).RepoSizeBytes; got != tt.newSize {
				t.Errorf("RepoSizeBytes = %d, want %d: the size is recorded either way", got, tt.newSize)
			}
			if got := len(e.notifier.shrunk) > 0; got != tt.wantAlert {
				t.Fatalf("alerted = %v, want %v", got, tt.wantAlert)
			}
			if !tt.wantAlert {
				return
			}
			r := e.notifier.shrunk[0]
			if r.PreviousBytes != gib || r.Bytes != tt.newSize || !r.PreviousAt.Equal(measured) || !r.Destination.RetentionHeld {
				t.Errorf("alert = %+v", r)
			}
			if e.load(t).ExternalRemovalAt == nil {
				t.Error("ExternalRemovalAt not set")
			}
			if logs := e.auditActions(t); len(logs) != 1 || logs[0].Action != ActionRepositoryShrunk {
				t.Errorf("audit = %+v, want one %s entry", logs, ActionRepositoryShrunk)
			}
		})
	}
}
