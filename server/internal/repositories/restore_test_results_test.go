package repositories

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

func TestLatestBySource(t *testing.T) {
	ctx := context.Background()
	gdb := newTestDB(t)
	fx := newJobFixture(t, gdb)
	jobs, snapshots := NewJobRepository(gdb), NewSnapshotRepository(gdb)
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)

	// backup records a backup on the given day with the snapshots of its files
	// and of a command source ("" for none).
	backup := func(day int, status, files, dump string) {
		t.Helper()
		job := &db.Job{PolicyID: &fx.policyID, AgentID: fx.agentID, Type: "backup", Status: status}
		if err := jobs.Create(ctx, job); err != nil {
			t.Fatalf("create job: %v", err)
		}
		if err := jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: fx.destID, Status: status}); err != nil {
			t.Fatalf("create job destination: %v", err)
		}
		if dump != "" {
			if err := jobs.UpsertDestinationCommandResult(ctx, job.ID, fx.destID, "app-db", "succeeded", nil, nil, dump, 1, ""); err != nil {
				t.Fatalf("create command result: %v", err)
			}
		}
		for _, id := range []string{files, dump} {
			if id == "" {
				continue
			}
			if err := snapshots.Create(ctx, &db.Snapshot{
				PolicyID: &fx.policyID, DestinationID: fx.destID, JobID: &job.ID, SnapshotID: id,
				SnapshotAt: base.AddDate(0, 0, day), Tags: "[]", Sources: "[]",
			}); err != nil {
				t.Fatalf("create snapshot: %v", err)
			}
		}
	}
	latest := func(step string, want ...SourceSnapshot) {
		t.Helper()
		got, err := snapshots.LatestBySource(ctx, fx.policyID, fx.destID)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %+v, %v; want %+v", step, got, err, want)
		}
	}

	latest("no snapshot")
	backup(1, "failed", "files-1", "")
	latest("only an incomplete snapshot", SourceSnapshot{SnapshotID: "files-1"})
	backup(3, "succeeded", "files-3", "dump-3")
	backup(2, "succeeded", "files-2", "dump-2")
	latest("the newest by date", SourceSnapshot{SnapshotID: "files-3"}, SourceSnapshot{"dump-3", "app-db"})
	// restic could not read some files: the last complete one is better. The
	// dump of the same backup is not affected.
	backup(4, "failed", "files-4", "dump-4")
	latest("a newer incomplete snapshot", SourceSnapshot{SnapshotID: "files-3"}, SourceSnapshot{"dump-4", "app-db"})

	if got, err := snapshots.LatestBySource(ctx, uuid.New(), fx.destID); err != nil || len(got) != 0 {
		t.Errorf("another policy: %+v, %v; want nothing", got, err)
	}
}

func TestRecordRestoreTest(t *testing.T) {
	ctx := context.Background()
	gdb := newTestDB(t)
	fx := newJobFixture(t, gdb)
	policies, dests := NewPolicyRepository(gdb), NewDestinationRepository(gdb)
	if err := policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: fx.policyID, DestinationID: fx.destID}); err != nil {
		t.Fatalf("attach destination: %v", err)
	}
	load := func() db.PolicyDestination {
		t.Helper()
		got, err := policies.GetDestinations(ctx, fx.policyID)
		if err != nil || len(got) != 1 {
			t.Fatalf("GetDestinations = %+v, %v", got, err)
		}
		return got[0].PolicyDestination
	}
	record := func(destID uuid.UUID, status string, epoch int, at time.Time) (uuid.UUID, bool) {
		t.Helper()
		jobID := uuid.New()
		ok, err := policies.RecordRestoreTest(ctx, fx.policyID, destID, jobID, status, epoch, at)
		if err != nil {
			t.Fatalf("RecordRestoreTest: %v", err)
		}
		return jobID, ok
	}
	at := time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

	job, ok := record(fx.destID, restoretest.StatusPassed, 0, at)
	if got := load(); !ok || got.LastRestoreTestStatus != restoretest.StatusPassed || *got.LastRestoreTestJobID != job ||
		!got.LastRestoreTestAt.Equal(at) || !got.LastRestoreTestPassedAt.Equal(at) {
		t.Errorf("after a passed test: %v, %+v", ok, got)
	}
	// Anything else leaves the last passed test alone.
	for i, status := range []string{restoretest.StatusSkippedSize, restoretest.StatusSkippedDisk, restoretest.StatusFailed} {
		later := at.AddDate(0, 0, i+1)
		_, ok := record(fx.destID, status, 0, later)
		if got := load(); !ok || got.LastRestoreTestStatus != status || !got.LastRestoreTestAt.Equal(later) || !got.LastRestoreTestPassedAt.Equal(at) {
			t.Errorf("after %s: %v, %+v; want the last passed test unchanged", status, ok, got)
		}
	}
	if _, ok := record(uuid.New(), restoretest.StatusPassed, 0, at); ok {
		t.Error("a destination the policy does not have was recorded")
	}

	// Saving the policy replaces the rows, not what the tests found.
	policy, err := policies.GetByID(ctx, fx.policyID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	other := &db.Destination{Name: "other", Type: "local", Config: "{}"}
	if err := dests.Create(ctx, other); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	before := load()
	if err := policies.UpdateWithDestinations(ctx, policy, []db.PolicyDestination{
		{DestinationID: other.ID, Priority: 1}, {DestinationID: fx.destID, Priority: 2},
	}); err != nil {
		t.Fatalf("UpdateWithDestinations: %v", err)
	}
	byPolicy, err := policies.ListDestinationsByPolicies(ctx, []uuid.UUID{fx.policyID})
	if err != nil || len(byPolicy[fx.policyID]) != 2 {
		t.Fatalf("ListDestinationsByPolicies = %+v, %v; want two destinations", byPolicy, err)
	}
	added, kept := byPolicy[fx.policyID][0], byPolicy[fx.policyID][1]
	if added.LastRestoreTestStatus != "" || added.LastRestoreTestAt != nil {
		t.Errorf("new destination = %+v, want no restore test", added)
	}
	if kept.LastRestoreTestStatus != before.LastRestoreTestStatus || *kept.LastRestoreTestJobID != *before.LastRestoreTestJobID ||
		!kept.LastRestoreTestAt.Equal(*before.LastRestoreTestAt) || !kept.LastRestoreTestPassedAt.Equal(*before.LastRestoreTestPassedAt) {
		t.Errorf("kept destination = %+v, want %+v", kept, before)
	}
	if err := policies.RemoveDestination(ctx, fx.policyID, other.ID); err != nil {
		t.Fatalf("RemoveDestination: %v", err)
	}

	// A new repository: the old tests say nothing about it, not even one that
	// was running meanwhile.
	if err := dests.ResetRepoInitialized(ctx, fx.destID); err != nil {
		t.Fatalf("ResetRepoInitialized: %v", err)
	}
	if _, ok := record(fx.destID, restoretest.StatusPassed, 0, at); ok {
		t.Error("a test of the replaced repository was recorded")
	}
	if got := load(); got.LastRestoreTestStatus != "" || got.LastRestoreTestAt != nil || got.LastRestoreTestJobID != nil || got.LastRestoreTestPassedAt != nil {
		t.Errorf("after the repository was replaced: %+v, want no restore test", got)
	}
	if _, ok := record(fx.destID, restoretest.StatusPassed, 1, at); !ok {
		t.Error("a test of the new repository was not recorded")
	}
}

func TestListWithRestoreTests(t *testing.T) {
	ctx := context.Background()
	gdb := newTestDB(t)
	fx := newJobFixture(t, gdb) // its policy has them off
	policies := NewPolicyRepository(gdb)
	create := func(name, mode, schedule string, enabled bool) uuid.UUID {
		t.Helper()
		p := &db.Policy{AgentID: fx.agentID, Name: name, Schedule: "@daily", Sources: "[]", Enabled: true,
			RestoreTestMode: mode, RestoreTestSchedule: schedule}
		if err := policies.Create(ctx, p); err != nil {
			t.Fatalf("create policy: %v", err)
		}
		if !enabled { // default:true, so turned off after Create
			if err := gdb.Model(p).UpdateColumn("enabled", false).Error; err != nil {
				t.Fatalf("disable policy: %v", err)
			}
		}
		return p.ID
	}
	want := []uuid.UUID{
		create("restore", restoretest.ModeRestore, "0 5 * * 0", true),
		create("verify", restoretest.ModeRestoreVerify, "0 5 * * 0", true),
	}
	create("off", restoretest.ModeOff, "0 5 * * 0", true)
	create("no schedule", restoretest.ModeRestore, "", true)
	create("paused", restoretest.ModeRestore, "0 5 * * 0", false)

	got, err := policies.ListWithRestoreTests(ctx)
	if err != nil {
		t.Fatalf("ListWithRestoreTests: %v", err)
	}
	var ids []uuid.UUID
	for i := range got {
		ids = append(ids, got[i].ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("ListWithRestoreTests = %v, want %v", ids, want)
	}
}

func TestRestoreTestJobs(t *testing.T) {
	ctx := context.Background()
	gdb := newTestDB(t)
	fx := newJobFixture(t, gdb)
	jobs := NewJobRepository(gdb)
	job := &db.Job{PolicyID: &fx.policyID, AgentID: fx.agentID, Type: db.JobTypeRestoreTest, Status: "waiting"}
	if err := jobs.Create(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: fx.destID, Status: "pending"}); err != nil {
		t.Fatalf("create job destination: %v", err)
	}
	active := func(policyID uuid.UUID) bool {
		t.Helper()
		got, err := jobs.HasActivePolicyJobOfType(ctx, db.JobTypeRestoreTest, policyID, fx.destID)
		if err != nil {
			t.Fatalf("HasActivePolicyJobOfType: %v", err)
		}
		return got
	}
	if !active(fx.policyID) || active(uuid.New()) {
		t.Errorf("active = %v, other policy %v; want true, false", active(fx.policyID), active(uuid.New()))
	}

	if err := jobs.SetDestinationRestoreTest(ctx, job.ID, fx.destID, restoretest.StatusSkippedSize, 12, 3456); err != nil {
		t.Fatalf("SetDestinationRestoreTest: %v", err)
	}
	got, err := jobs.ListDestinationsByJob(ctx, job.ID)
	if err != nil || len(got) != 1 || got[0].RestoreTestStatus != restoretest.StatusSkippedSize || got[0].RestoreTestFiles != 12 || got[0].RestoreTestBytes != 3456 {
		t.Errorf("job destination = %+v, %v; want the stored result", got, err)
	}
	if err := jobs.SetDestinationRestoreTest(ctx, job.ID, uuid.New(), restoretest.StatusPassed, 1, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetDestinationRestoreTest on another destination = %v, want ErrNotFound", err)
	}

	if err := jobs.UpdateStatus(ctx, job.ID, "failed", nil, nil, "x"); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if active(fx.policyID) {
		t.Error("a finished test still counts as active")
	}
}
