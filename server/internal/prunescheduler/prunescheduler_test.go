package prunescheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/retentionscheduler"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/retention"
)

var updateContract = flag.Bool("update-contract", false, "rewrite the prune payload golden file")

// recordingStream is a minimal proto.AgentService_StreamJobsServer that
// keeps the assignments it was sent.
type recordingStream struct {
	sent []*proto.JobAssignment
}

func (r *recordingStream) Send(a *proto.JobAssignment) error {
	r.sent = append(r.sent, a)
	return nil
}
func (r *recordingStream) SetHeader(_ metadata.MD) error  { return nil }
func (r *recordingStream) SendHeader(_ metadata.MD) error { return nil }
func (r *recordingStream) SetTrailer(_ metadata.MD)       {}
func (r *recordingStream) Context() context.Context       { return context.Background() }
func (r *recordingStream) SendMsg(_ any) error            { return nil }
func (r *recordingStream) RecvMsg(_ any) error            { return nil }

type testEnv struct {
	dests    repositories.DestinationRepository
	policies repositories.PolicyRepository
	agents   repositories.AgentRepository
	jobs     repositories.JobRepository
	agentMgr *agentmanager.Manager
	queue    *destqueue.Dispatcher
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("db.InitEncryption: %v", err)
	}
	gormDB := dbtest.New(t)
	e := &testEnv{
		dests:    repositories.NewDestinationRepository(gormDB),
		policies: repositories.NewPolicyRepository(gormDB),
		agents:   repositories.NewAgentRepository(gormDB),
		jobs:     repositories.NewJobRepository(gormDB),
		agentMgr: agentmanager.New(zap.NewNop()),
	}
	e.queue = destqueue.New(e.jobs, e.dests, repositories.NewSettingsRepository(gormDB), e.agentMgr, zap.NewNop())
	return e
}

func (e *testEnv) newScheduler(t *testing.T) *PruneScheduler {
	t.Helper()
	s, err := New(e.dests, e.jobs, e.agents, e.agentMgr, zap.NewNop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.SetQueue(e.queue)
	e.queue.RegisterStarter(JobType, s)
	return s
}

// createAgent creates a connected agent, with or without the retention
// options capability, and returns it with its stream.
func (e *testEnv) createAgent(t *testing.T, capable bool) (*db.Agent, *recordingStream) {
	t.Helper()
	a := &db.Agent{Name: "maintenance-agent", Status: "online", RetentionOptionsAvailable: capable}
	if err := e.agents.Create(context.Background(), a); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	stream := &recordingStream{}
	e.agentMgr.Register(a.ID.String(), "host", false, stream)
	return a, stream
}

// createDestination creates a destination with retention on, a prune
// schedule, a maintenance agent and a known repository password.
func (e *testEnv) createDestination(t *testing.T, agentID uuid.UUID, mutate func(*db.Destination)) *db.Destination {
	t.Helper()
	d := &db.Destination{
		Name: "d", Type: "local", Config: `{"path":"/tmp/r"}`, Enabled: true,
		RetentionEnabled: true, RetentionDaily: 7, RetentionSchedule: "0 2 * * *", RetentionAgentID: &agentID,
		PruneSchedule: "0 4 * * 0", PruneMaxUnused: "10%", RepoPassword: "imported-pass",
	}
	if mutate != nil {
		mutate(d)
	}
	if err := e.dests.Create(context.Background(), d); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	return d
}

func TestTriggerNow_Success(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	agent, stream := e.createAgent(t, true)
	dest := e.createDestination(t, agent.ID, nil)

	job, err := e.newScheduler(t).TriggerNow(ctx, dest.ID)
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	if job.Type != JobType || job.PolicyID != nil {
		t.Errorf("job type %q, policy %v; want prune without policy", job.Type, job.PolicyID)
	}
	if len(stream.sent) != 1 || stream.sent[0].Type != proto.JobType_JOB_TYPE_FORGET {
		t.Fatalf("assignments = %+v, want one JOB_TYPE_FORGET", stream.sent)
	}
	var payload prunePayload
	if err := json.Unmarshal(stream.sent[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if !payload.PruneOnly || !payload.Prune.Separate || payload.Prune.MaxUnused != "10%" ||
		len(payload.Tags) != 0 || payload.RepoPassword != "imported-pass" {
		t.Errorf("payload = %+v, want a prune-only job with max unused 10%% and the repository password", payload)
	}
	if locks, err := e.dests.ListLocks(ctx, []uuid.UUID{dest.ID}); err != nil || len(locks) != 1 ||
		locks[0].JobID != job.ID || locks[0].Mode != db.LockExclusive {
		t.Errorf("destination locks = %+v, %v; want the prune holding it exclusive", locks, err)
	}
	if _, err := e.newScheduler(t).TriggerNow(ctx, dest.ID); err == nil {
		t.Error("a second prune was started while the first one runs")
	}
}

func TestTriggerNow_Refused(t *testing.T) {
	tests := map[string]struct {
		capable bool
		mutate  func(*db.Destination)
		want    error
	}{
		"agent without the capability": {capable: false, want: retentionscheduler.ErrRetentionOptionsUnsupported},
		"no prune schedule":            {capable: true, mutate: func(d *db.Destination) { d.PruneSchedule = "" }},
		"append-only":                  {capable: true, mutate: func(d *db.Destination) { d.AppendOnly = true; d.RetentionEnabled = false }},
		"no repository password":       {capable: true, mutate: func(d *db.Destination) { d.RepoPassword = "" }},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			agent, stream := e.createAgent(t, tt.capable)
			dest := e.createDestination(t, agent.ID, tt.mutate)
			job, err := e.newScheduler(t).TriggerNow(context.Background(), dest.ID)
			if err == nil || job != nil {
				t.Fatalf("TriggerNow = %v, %v; want an error and no job", job, err)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if len(stream.sent) != 0 {
				t.Errorf("assignments sent = %d, want 0", len(stream.sent))
			}
		})
	}
}

func TestTriggerNow_DestinationBusy_Queues(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	agent, stream := e.createAgent(t, true)
	dest := e.createDestination(t, agent.ID, nil)

	// A retention sweep holds the destination: the prune waits for it.
	holder := &db.Job{AgentID: agent.ID, Type: "retention", Status: "running"}
	if err := e.jobs.Create(ctx, holder); err != nil {
		t.Fatalf("create holder job: %v", err)
	}
	if acquired, err := e.dests.TryAcquireBusyAll(ctx, []uuid.UUID{dest.ID}, holder.ID, db.LockExclusive); err != nil || !acquired {
		t.Fatalf("TryAcquireBusyAll (holder): acquired=%v err=%v", acquired, err)
	}

	job, err := e.newScheduler(t).TriggerNow(ctx, dest.ID)
	if err != nil {
		t.Fatalf("TriggerNow on a busy destination: %v (want the prune queued)", err)
	}
	if got, _ := e.jobs.GetByID(ctx, job.ID); got.Status != "waiting" || len(stream.sent) != 0 {
		t.Errorf("job status %q, %d sent; want waiting, none sent", got.Status, len(stream.sent))
	}

	if err := e.jobs.UpdateStatus(ctx, holder.ID, "succeeded", nil, nil, ""); err != nil {
		t.Fatalf("finish holder: %v", err)
	}
	e.queue.Drain(ctx)
	if got, _ := e.jobs.GetByID(ctx, job.ID); got.Status != "pending" || len(stream.sent) != 1 {
		t.Errorf("after drain: job status %q, %d sent; want pending (dispatched), 1 sent", got.Status, len(stream.sent))
	}
}

// TestStartQueued_SettingsChanged_Fails: a prune that waited while its
// destination stopped pruning on its own schedule is closed as failed.
func TestStartQueued_SettingsChanged_Fails(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	agent, stream := e.createAgent(t, true)
	dest := e.createDestination(t, agent.ID, func(d *db.Destination) { d.PruneSchedule = "" })

	job := &db.Job{AgentID: agent.ID, Type: JobType, Status: "waiting"}
	if err := e.jobs.Create(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := e.jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: dest.ID, Status: "pending"}); err != nil {
		t.Fatalf("create job destination: %v", err)
	}
	admitAll := func(context.Context, []uuid.UUID) (bool, error) { return true, nil }
	if err := e.newScheduler(t).StartQueued(ctx, job, admitAll); err != nil {
		t.Fatalf("StartQueued: %v", err)
	}
	if got, _ := e.jobs.GetByID(ctx, job.ID); got.Status != "failed" || len(stream.sent) != 0 {
		t.Errorf("job status %q, %d sent; want failed, none sent", got.Status, len(stream.sent))
	}
}

func TestEligible(t *testing.T) {
	base := db.Destination{Enabled: true, RetentionEnabled: true, PruneSchedule: "0 4 * * 0"}
	tests := []struct {
		name   string
		mutate func(*db.Destination)
		want   bool
	}{
		{"own prune schedule", func(*db.Destination) {}, true},
		{"prunes with every sweep", func(d *db.Destination) { d.PruneSchedule = "" }, false},
		{"destination disabled", func(d *db.Destination) { d.Enabled = false }, false},
		{"retention off", func(d *db.Destination) { d.RetentionEnabled = false }, false},
		{"append-only", func(d *db.Destination) { d.AppendOnly = true }, false},
	}
	for _, tt := range tests {
		d := base
		tt.mutate(&d)
		if got := eligible(&d); got != tt.want {
			t.Errorf("%s: eligible = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestStart_SchedulesOnlyOwnPruneSchedules(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	agent, _ := e.createAgent(t, true)
	e.createDestination(t, agent.ID, nil)
	e.createDestination(t, agent.ID, func(d *db.Destination) { d.Name = "inline"; d.PruneSchedule = "" })
	s := e.newScheduler(t)
	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = s.Stop() }()
	if got := len(s.cron.Jobs()); got != 1 {
		t.Errorf("scheduled jobs = %d, want 1 (only the destination with its own prune schedule)", got)
	}
}

// TestPrunePayloadContract pins the JSON the server sends for a prune job
// (shared/testdata/contract/prune.json). The agent test decodes the same
// file as its retention sweep payload, so a field rename on either side
// fails a test.
func TestPrunePayloadContract(t *testing.T) {
	const path = "../../../shared/testdata/contract/prune.json"
	payload := prunePayload{
		Destination: destinationPayload{
			DestinationID: "dest-1",
			Type:          "s3",
			RepoURL:       "s3:https://s3.example.com/bucket/repo",
			Credentials:   `{"access_key_id":"key"}`,
			Config:        `{"endpoint":"s3.example.com"}`,
			Env:           map[string]string{"AWS_ACCESS_KEY_ID": "key"},
		},
		RepoPassword: "repo-secret",
		Tags:         []string{},
		Prune:        retention.Prune{Separate: true, MaxUnused: "10%"},
		PruneOnly:    true,
	}
	got, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if *updateContract {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update-contract): %v", err)
	}
	var gotV, wantV any
	if err := json.Unmarshal(got, &gotV); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantV); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotV, wantV) {
		t.Errorf("payload differs from prune.json (run with -update-contract if intended)\ngot:  %s\nwant: %s", got, want)
	}
}
