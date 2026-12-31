package restoretestscheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"
	"gorm.io/gorm"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	"github.com/arkeep-io/arkeep/server/internal/healthcheck"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// recordingStream is an agent connection that keeps the assignments it was
// sent.
type recordingStream struct {
	sent []*proto.JobAssignment
}

func (r *recordingStream) Send(a *proto.JobAssignment) error {
	r.sent = append(r.sent, a)
	return nil
}
func (r *recordingStream) SetHeader(metadata.MD) error  { return nil }
func (r *recordingStream) SendHeader(metadata.MD) error { return nil }
func (r *recordingStream) SetTrailer(metadata.MD)       {}
func (r *recordingStream) Context() context.Context     { return context.Background() }
func (r *recordingStream) SendMsg(any) error            { return nil }
func (r *recordingStream) RecvMsg(any) error            { return nil }

func (r *recordingStream) payload(t *testing.T, i int) restoreTestPayload {
	t.Helper()
	if len(r.sent) <= i {
		t.Fatalf("%d assignments sent, want more than %d", len(r.sent), i)
	}
	if got := r.sent[i].Type; got != proto.JobType_JOB_TYPE_RESTORE_TEST {
		t.Errorf("assignment type = %v, want RESTORE_TEST", got)
	}
	var p restoreTestPayload
	if err := json.Unmarshal(r.sent[i].Payload, &p); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	return p
}

// testEnv is a policy with restore tests on, attached to the destinations nas
// and usb. Each has a snapshot of its files, and its agent is connected.
type testEnv struct {
	gdb       *gorm.DB
	dests     repositories.DestinationRepository
	policies  repositories.PolicyRepository
	agents    repositories.AgentRepository
	jobs      repositories.JobRepository
	snapshots repositories.SnapshotRepository
	agentMgr  *agentmanager.Manager
	queue     *destqueue.Dispatcher
	sched     *RestoreTestScheduler

	agent    *db.Agent
	stream   *recordingStream
	session  agentmanager.SessionToken
	policy   *db.Policy
	nas, usb *db.Destination
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("db.InitEncryption: %v", err)
	}
	ctx := context.Background()
	gdb := dbtest.New(t)
	e := &testEnv{
		gdb:       gdb,
		dests:     repositories.NewDestinationRepository(gdb),
		policies:  repositories.NewPolicyRepository(gdb),
		agents:    repositories.NewAgentRepository(gdb),
		jobs:      repositories.NewJobRepository(gdb),
		snapshots: repositories.NewSnapshotRepository(gdb),
		agentMgr:  agentmanager.New(zap.NewNop()),
		stream:    &recordingStream{},
	}
	e.queue = destqueue.New(e.jobs, e.dests, repositories.NewSettingsRepository(gdb), e.agentMgr, zap.NewNop())
	sched, err := New(e.policies, e.dests, e.snapshots, e.jobs, e.agents, e.agentMgr, zap.NewNop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sched.SetQueue(e.queue)
	e.queue.RegisterStarter(db.JobTypeRestoreTest, sched)
	e.sched = sched

	e.agent = e.createAgent(t, "web", true)
	e.session = e.agentMgr.Register(e.agent.ID.String(), "host", false, e.stream)
	e.nas = &db.Destination{Name: "nas", Type: "local", Config: `{"path":"/mnt/nas"}`, Enabled: true}
	e.usb = &db.Destination{Name: "usb", Type: "local", Config: `{"path":"/mnt/usb"}`, Enabled: true}
	e.policy = &db.Policy{
		Name: "nightly", AgentID: e.agent.ID, Schedule: "@daily", Enabled: true,
		Sources:             `[{"type":"directory","path":"/data"}]`,
		RepoPassword:        "policy-pass",
		RestoreTestMode:     restoretest.ModeRestoreVerify,
		RestoreTestSchedule: DefaultSchedule,
		RestoreTestMaxBytes: 5 << 20,
	}
	if err := e.policies.Create(ctx, e.policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	for i, d := range []*db.Destination{e.nas, e.usb} {
		if err := e.dests.Create(ctx, d); err != nil {
			t.Fatalf("create destination: %v", err)
		}
		if err := e.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: e.policy.ID, DestinationID: d.ID, Priority: i}); err != nil {
			t.Fatalf("attach destination: %v", err)
		}
		e.backup(t, d, "files-"+d.Name, "")
	}
	return e
}

func (e *testEnv) createAgent(t *testing.T, name string, restoreTests bool) *db.Agent {
	t.Helper()
	a := &db.Agent{Name: name, Status: "offline", RestoreTestAvailable: restoreTests}
	if err := e.agents.Create(context.Background(), a); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	return a
}

// backup records a finished backup of the policy with one snapshot: the one of
// the command source, or of the files when command is "".
func (e *testEnv) backup(t *testing.T, d *db.Destination, snapshotID, command string) {
	t.Helper()
	ctx := context.Background()
	job := &db.Job{PolicyID: &e.policy.ID, AgentID: e.agent.ID, Type: "backup", Status: "succeeded"}
	if err := e.jobs.Create(ctx, job); err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if err := e.jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: d.ID, Status: "succeeded"}); err != nil {
		t.Fatalf("create backup destination: %v", err)
	}
	if command != "" {
		if err := e.jobs.UpsertDestinationCommandResult(ctx, job.ID, d.ID, command, "succeeded", nil, nil, snapshotID, 1, ""); err != nil {
			t.Fatalf("create command result: %v", err)
		}
	}
	if err := e.snapshots.Create(ctx, &db.Snapshot{
		PolicyID: &e.policy.ID, DestinationID: d.ID, JobID: &job.ID, SnapshotID: snapshotID,
		SnapshotAt: time.Now().UTC(), Tags: "[]", Sources: "[]",
	}); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := e.dests.MarkRepoInitialized(ctx, d.ID, time.Now().UTC()); err != nil {
		t.Fatalf("mark repository initialized: %v", err)
	}
}

// hold claims the destination for a running job of jobType, and returns the
// function that ends it.
func (e *testEnv) hold(t *testing.T, d *db.Destination, jobType string) (finish func()) {
	t.Helper()
	ctx := context.Background()
	job := &db.Job{AgentID: e.agent.ID, Type: jobType, Status: "running"}
	if err := e.jobs.Create(ctx, job); err != nil {
		t.Fatalf("create holder: %v", err)
	}
	if ok, err := e.dests.TryAcquireBusyAll(ctx, []uuid.UUID{d.ID}, job.ID, db.LockModeFor(jobType)); err != nil || !ok {
		t.Fatalf("hold destination: %v, %v", ok, err)
	}
	return func() {
		t.Helper()
		if err := e.jobs.UpdateStatus(ctx, job.ID, "succeeded", nil, nil, ""); err != nil {
			t.Fatalf("finish holder: %v", err)
		}
	}
}

func (e *testEnv) trigger(t *testing.T) []Result {
	t.Helper()
	results, err := e.sched.TriggerNow(context.Background(), e.policy.ID)
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	return results
}

func (e *testEnv) updatePolicy(t *testing.T, mutate func(*db.Policy)) {
	t.Helper()
	mutate(e.policy)
	if err := e.policies.Update(context.Background(), e.policy); err != nil {
		t.Fatalf("update policy: %v", err)
	}
}

func (e *testEnv) job(t *testing.T, id uuid.UUID) *db.Job {
	t.Helper()
	job, err := e.jobs.GetByID(context.Background(), id)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	return job
}

func (e *testEnv) restoreTestJobs(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.gdb.Model(&db.Job{}).Where("type = ?", db.JobTypeRestoreTest).Count(&n).Error; err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	return n
}

// TestTriggerNow: every destination gets a job of its own, run by the policy's
// agent with what its backups use.
func TestTriggerNow(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	results := e.trigger(t)
	if len(results) != 2 || len(e.stream.sent) != 2 {
		t.Fatalf("%d results and %d assignments, want 2 of each", len(results), len(e.stream.sent))
	}
	for i, d := range []*db.Destination{e.nas, e.usb} {
		r := results[i]
		if r.Err != nil || r.DestinationID != d.ID || r.DestinationName != d.Name {
			t.Fatalf("result %d = %+v, want a job on %s", i, r, d.Name)
		}
		if r.Job.Type != db.JobTypeRestoreTest || r.Job.PolicyID == nil || *r.Job.PolicyID != e.policy.ID || r.Job.AgentID != e.agent.ID {
			t.Errorf("job on %s = %+v, want a restore test of the policy on its agent", d.Name, r.Job)
		}
		if a := e.stream.sent[i]; a.JobId != r.Job.ID.String() || a.PolicyId != e.policy.ID.String() {
			t.Errorf("assignment %d = job %s, policy %s", i, a.JobId, a.PolicyId)
		}
		p := e.stream.payload(t, i)
		if p.Destination.DestinationID != d.ID.String() || p.Destination.RepoURL != "/mnt/"+d.Name || p.RepoPassword != "policy-pass" {
			t.Errorf("payload on %s = %+v, want its repository", d.Name, p)
		}
		if p.Mode != restoretest.ModeRestoreVerify || p.MaxBytes != 5<<20 {
			t.Errorf("payload settings = %q, %d; want the policy's", p.Mode, p.MaxBytes)
		}
		if want := []restoreTestSnapshot{{ResticSnapshotID: "files-" + d.Name}}; !slices.Equal(p.Snapshots, want) {
			t.Errorf("payload snapshots = %+v, want %+v", p.Snapshots, want)
		}
		locks, err := e.dests.ListLocks(ctx, []uuid.UUID{d.ID})
		if err != nil || len(locks) != 1 || locks[0].JobID != r.Job.ID || locks[0].Mode != db.LockShared {
			t.Errorf("locks of %s = %+v, %v; want a shared one of the test", d.Name, locks, err)
		}
	}
}

// TestTriggerNow_Repository: the test reads the repository as a restore would,
// with the credentials of the backups and not those of the maintenance
// (ADR 0031), and remembers which repository it was created for.
func TestTriggerNow_Repository(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	if err := e.dests.ResetRepoInitialized(ctx, e.nas.ID); err != nil {
		t.Fatalf("ResetRepoInitialized: %v", err)
	}
	dest, err := e.dests.GetByID(ctx, e.nas.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	const backup = `{"access_key":"BACKUPKEY","secret_key":"backup-secret"}`
	dest.Type, dest.Config, dest.Credentials = "s3", `{"bucket":"b","endpoint":"s3.example.com"}`, backup
	dest.MaintenanceCredentials = `{"access_key":"MAINTENANCEKEY","secret_key":"maintenance-secret"}`
	if err := e.dests.Update(ctx, dest); err != nil {
		t.Fatalf("update destination: %v", err)
	}

	r := e.trigger(t)[0]
	if r.Err != nil {
		t.Fatalf("result = %+v, want a job", r)
	}
	if p := e.stream.payload(t, 0); p.Destination.Credentials != backup || p.Destination.Env["AWS_ACCESS_KEY_ID"] != "BACKUPKEY" {
		t.Errorf("payload destination = %+v, want the backup credentials", p.Destination)
	}
	params, err := ParseParams(r.Job.Params)
	if err != nil || params != (Params{Mode: restoretest.ModeRestoreVerify, MaxBytes: 5 << 20, RepoEpoch: 1}) {
		t.Errorf("job params = %+v, %v; want the policy's settings and the repository's epoch", params, err)
	}
}

// TestTriggerNow_Snapshots: the newest snapshot of the files and of each
// command source the policy still has.
func TestTriggerNow_Snapshots(t *testing.T) {
	const files, dump = `{"type":"directory","path":"/data"}`, `{"type":"command","path":"pg_dump app","label":"app-db"}`
	for _, tt := range []struct {
		name, sources string
		want          []restoreTestSnapshot
	}{
		{"files and command", "[" + files + "," + dump + "]", []restoreTestSnapshot{{ResticSnapshotID: "files-new"}, {ResticSnapshotID: "dump-new", CommandSource: "app-db"}}},
		{"command removed", "[" + files + "]", []restoreTestSnapshot{{ResticSnapshotID: "files-new"}}},
		{"files removed", "[" + dump + "]", []restoreTestSnapshot{{ResticSnapshotID: "dump-new", CommandSource: "app-db"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.usb.Enabled = false
			if err := e.dests.Update(context.Background(), e.usb); err != nil {
				t.Fatalf("disable usb: %v", err)
			}
			e.updatePolicy(t, func(p *db.Policy) { p.Sources = tt.sources })
			for _, id := range []string{"old", "new"} {
				e.backup(t, e.nas, "files-"+id, "")
				e.backup(t, e.nas, "dump-"+id, "app-db")
			}
			if results := e.trigger(t); len(results) != 1 || results[0].Err != nil {
				t.Fatalf("results = %+v, want one job: the disabled destination is not tested", results)
			}
			if got := e.stream.payload(t, 0).Snapshots; !slices.Equal(got, tt.want) {
				t.Errorf("snapshots = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestTriggerNow_Refused: a test that cannot run leaves no job behind.
func TestTriggerNow_Refused(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T, e *testEnv)
		want  string
	}{
		{"agent offline", func(_ *testing.T, e *testEnv) { e.agentMgr.Deregister(e.agent.ID.String(), e.session) }, "is not connected"},
		{"agent too old", func(t *testing.T, e *testEnv) {
			e.agent.RestoreTestAvailable = false
			if err := e.agents.Update(ctx, e.agent); err != nil {
				t.Fatalf("update agent: %v", err)
			}
		}, "does not support restore tests"},
		{"no snapshot", func(t *testing.T, e *testEnv) {
			if err := e.gdb.Exec("DELETE FROM snapshots").Error; err != nil {
				t.Fatalf("delete snapshots: %v", err)
			}
		}, "no snapshot"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			tt.setup(t, e)
			results := e.trigger(t)
			if len(results) != 2 {
				t.Fatalf("results = %+v, want one per destination", results)
			}
			for _, r := range results {
				if r.Job != nil || r.Err == nil || !strings.Contains(r.Err.Error(), tt.want) {
					t.Errorf("result = %+v, want no job and an error with %q", r, tt.want)
				}
			}
			if n := e.restoreTestJobs(t); n != 0 {
				t.Errorf("%d jobs created, want none", n)
			}
		})
	}

	e := newTestEnv(t)
	e.updatePolicy(t, func(p *db.Policy) { p.RestoreTestMode = restoretest.ModeOff })
	if _, err := e.sched.TriggerNow(ctx, e.policy.ID); err != ErrOff {
		t.Errorf("TriggerNow with restore tests off = %v, want ErrOff", err)
	}
}

// TestTriggerNow_BusyDestination: a restore test runs next to a backup, and
// waits for the jobs that change or lock the repository.
func TestTriggerNow_BusyDestination(t *testing.T) {
	ctx := context.Background()
	t.Run("backup", func(t *testing.T) {
		e := newTestEnv(t)
		e.hold(t, e.nas, "backup")
		if r := e.trigger(t)[0]; r.Err != nil || e.job(t, r.Job.ID).Status != "pending" {
			t.Errorf("test during a backup = %+v, want it started", r)
		}
	})
	for _, jobType := range []string{"retention", "check", "repair"} {
		t.Run(jobType, func(t *testing.T) {
			e := newTestEnv(t)
			finish := e.hold(t, e.nas, jobType)
			r := e.trigger(t)[0]
			if r.Err != nil || e.job(t, r.Job.ID).Status != "waiting" {
				t.Fatalf("test during a %s = %+v, want it queued", jobType, r)
			}
			if again := e.trigger(t)[0]; again.Job != nil || again.Err != errAlreadyActive {
				t.Errorf("second test = %+v, want errAlreadyActive", again)
			}
			sent := len(e.stream.sent)

			// A sweep removed the snapshot the test was created for.
			if err := e.gdb.Exec("DELETE FROM snapshots WHERE destination_id = ?", e.nas.ID).Error; err != nil {
				t.Fatalf("delete snapshot: %v", err)
			}
			e.backup(t, e.nas, "files-later", "")
			finish()
			e.queue.Drain(ctx)
			if got := e.job(t, r.Job.ID).Status; got != "pending" || len(e.stream.sent) != sent+1 {
				t.Fatalf("after the %s: status %q, %d assignments; want pending, %d", jobType, got, len(e.stream.sent), sent+1)
			}
			if got := e.stream.payload(t, sent).Snapshots; len(got) != 1 || got[0].ResticSnapshotID != "files-later" {
				t.Errorf("snapshots = %+v, want the one there is now", got)
			}
		})
	}
}

// TestStartQueued_NoLongerApplies: a queued test that makes no sense any more
// is closed as failed, and leaves the destination free.
func TestStartQueued_NoLongerApplies(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T, e *testEnv) error
		want  string
	}{
		{"policy deleted", func(_ *testing.T, e *testEnv) error { return e.policies.Delete(ctx, e.policy.ID) }, "policy was deleted"},
		{"destination detached", func(_ *testing.T, e *testEnv) error {
			return e.policies.RemoveDestination(ctx, e.policy.ID, e.nas.ID)
		}, "no longer has this destination"},
		{"agent changed", func(t *testing.T, e *testEnv) error {
			other := e.createAgent(t, "other", true)
			e.updatePolicy(t, func(p *db.Policy) { p.AgentID = other.ID })
			return nil
		}, "agent changed"},
		{"snapshots gone", func(_ *testing.T, e *testEnv) error { return e.gdb.Exec("DELETE FROM snapshots").Error }, "snapshots were removed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			finish := e.hold(t, e.nas, "retention")
			queued := e.trigger(t)[0].Job
			sent := len(e.stream.sent)
			if err := tt.setup(t, e); err != nil {
				t.Fatalf("setup: %v", err)
			}
			finish()
			e.queue.Drain(ctx)

			got := e.job(t, queued.ID)
			if got.Status != "failed" || !strings.Contains(got.Error, tt.want) {
				t.Errorf("job = %q %q, want failed with %q", got.Status, got.Error, tt.want)
			}
			if len(e.stream.sent) != sent {
				t.Error("the test was sent to the agent")
			}
			if locks, err := e.dests.ListLocks(ctx, []uuid.UUID{e.nas.ID}); err != nil || len(locks) != 0 {
				t.Errorf("locks = %+v, %v; want none", locks, err)
			}
		})
	}
}

// TestSchedule: a policy has an entry while it is enabled and its tests are
// on, whether it was there at the start or changed since.
func TestSchedule(t *testing.T) {
	e := newTestEnv(t)
	if err := e.sched.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		if err := e.sched.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if e.sched.IsRunning() {
			t.Error("IsRunning() = true after Stop")
		}
	})
	if !e.sched.IsRunning() {
		t.Error("IsRunning() = false after Start")
	}
	entries := func(step string, want int) {
		t.Helper()
		if got := len(e.sched.cron.Jobs()); got != want {
			t.Errorf("%s: %d entries, want %d", step, got, want)
		}
	}
	update := func(mutate func(*db.Policy)) {
		t.Helper()
		mutate(e.policy)
		if err := e.sched.UpdatePolicy(e.policy); err != nil {
			t.Fatalf("UpdatePolicy: %v", err)
		}
	}
	entries("started", 1)
	update(func(p *db.Policy) { p.RestoreTestSchedule = "0 6 * * 1" })
	entries("schedule changed", 1)
	update(func(p *db.Policy) { p.RestoreTestMode = restoretest.ModeOff })
	entries("turned off", 0)
	update(func(p *db.Policy) { p.RestoreTestMode = restoretest.ModeRestore })
	entries("turned on", 1)
	update(func(p *db.Policy) { p.Enabled = false })
	entries("policy paused", 0)
	update(func(p *db.Policy) { p.Enabled = true })
	e.sched.RemovePolicy(e.policy.ID)
	entries("policy deleted", 0)
}

// TestTick: a scheduled test that cannot run pings /fail, one with nothing to
// do yet or already in flight does not, and a paused policy is left alone.
func TestTick(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	var mu sync.Mutex
	var pings []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		pings = append(pings, r.URL.Path+" "+string(body))
	}))
	t.Cleanup(srv.Close)
	tick := func() []string {
		t.Helper()
		e.sched.tick(ctx, e.policy.ID)
		mu.Lock()
		defer mu.Unlock()
		got := pings
		pings = nil
		return got
	}
	e.sched.SetPinger(healthcheck.NewPinger(e.jobs, e.policies, e.dests, zap.NewNop()))
	e.updatePolicy(t, func(p *db.Policy) { p.RestoreTestHealthcheckURL = srv.URL + "/hc" })

	e.agentMgr.Deregister(e.agent.ID.String(), e.session)
	got := tick()
	if len(got) != 2 || !strings.HasPrefix(got[0], "/hc/fail ") || !strings.Contains(got[0], "destination: nas") || !strings.Contains(got[0], "is not connected") {
		t.Errorf("pings with the agent offline = %q, want a /fail with the reason for each destination", got)
	}

	e.agentMgr.Register(e.agent.ID.String(), "host", false, e.stream)
	e.updatePolicy(t, func(p *db.Policy) { p.Enabled = false })
	if got := tick(); len(got) != 0 || len(e.stream.sent) != 0 {
		t.Errorf("paused policy: pings %q and %d tests, want none", got, len(e.stream.sent))
	}

	e.updatePolicy(t, func(p *db.Policy) { p.Enabled = true })
	for i := range 2 { // the second finds the tests of the first in flight
		if got := tick(); len(got) != 0 || len(e.stream.sent) != 2 {
			t.Errorf("tick %d: pings %q and %d tests, want none and 2", i+1, got, len(e.stream.sent))
		}
	}

	fresh := newTestEnv(t)
	if err := fresh.gdb.Exec("DELETE FROM snapshots").Error; err != nil {
		t.Fatalf("delete snapshots: %v", err)
	}
	fresh.sched.SetPinger(healthcheck.NewPinger(fresh.jobs, fresh.policies, fresh.dests, zap.NewNop()))
	fresh.updatePolicy(t, func(p *db.Policy) { p.RestoreTestHealthcheckURL = srv.URL + "/hc" })
	e = fresh
	if got := tick(); len(got) != 0 {
		t.Errorf("pings before the first backup = %q, want none", got)
	}
}
