package integration_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	grpcserver "github.com/arkeep-io/arkeep/server/internal/grpc"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/restoretestscheduler"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// TestRestoreTest_FromTriggerToPolicy follows a restore test over gRPC: only an
// agent that reports the capability gets one, and what it reports ends up on
// the policy, with the destination free again.
func TestRestoreTest_FromTriggerToPolicy(t *testing.T) {
	ctx := context.Background()
	gdb := dbtest.New(t)
	agentRepo := repositories.NewAgentRepository(gdb)
	jobRepo := repositories.NewJobRepository(gdb)
	policyRepo := repositories.NewPolicyRepository(gdb)
	destRepo := repositories.NewDestinationRepository(gdb)
	snapshotRepo := repositories.NewSnapshotRepository(gdb)
	agentMgr := agentmanager.New(zap.NewNop())

	queue := destqueue.New(jobRepo, destRepo, repositories.NewSettingsRepository(gdb), agentMgr, zap.NewNop())
	sched, err := restoretestscheduler.New(policyRepo, destRepo, snapshotRepo, jobRepo, agentRepo, agentMgr, zap.NewNop())
	if err != nil {
		t.Fatalf("restoretestscheduler.New: %v", err)
	}
	sched.SetQueue(queue)
	queue.RegisterStarter(db.JobTypeRestoreTest, sched)
	srv := grpcserver.New(
		grpcserver.Config{SharedSecret: testAgentSecret, Queue: queue},
		agentMgr, agentRepo, jobRepo, snapshotRepo, policyRepo, destRepo,
		websocket.NewHub(), zap.NewNop(),
	)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srvCtx, cancel := context.WithCancel(ctx)
	go func() { _ = srv.Serve(srvCtx, lis) }()
	t.Cleanup(func() {
		cancel()
		time.Sleep(50 * time.Millisecond)
	})

	agent := newFakeAgent(t, lis.Addr().String())
	register := func(restoreTest bool) {
		t.Helper()
		resp, err := agent.client.Register(ctx, &proto.RegisterRequest{
			Hostname: "host", Version: "0.0.0-test", Os: "linux", Arch: "amd64", AgentId: agent.agentID,
			Capabilities: &proto.AgentCapabilities{RestoreTest: restoreTest},
		})
		if err != nil {
			t.Fatalf("Register: %v", err)
		}
		agent.agentID = resp.AgentId
	}
	register(true)
	agentID := mustParseUUID(t, agent.agentID)
	received, closeStream := agent.openStream(t)
	defer closeStream()
	pollUntil(t, 3*time.Second, func() bool { return agentMgr.IsConnected(agent.agentID) })

	dest := &db.Destination{Name: "nas", Type: "local", Config: `{"path":"/mnt/nas"}`, Enabled: true}
	if err := destRepo.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	policy := &db.Policy{
		Name: "nightly", AgentID: agentID, Schedule: "@daily", Enabled: true,
		Sources: `[{"type":"directory","path":"/data"}]`, RepoPassword: "secret",
		RestoreTestMode: restoretest.ModeRestore, RestoreTestMaxBytes: restoretest.DefaultMaxBytes,
	}
	if err := policyRepo.Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	if err := policyRepo.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
		t.Fatalf("attach destination: %v", err)
	}
	if err := snapshotRepo.Create(ctx, &db.Snapshot{
		PolicyID: &policy.ID, DestinationID: dest.ID, SnapshotID: "abc", SnapshotAt: time.Now().UTC(), Tags: "[]", Sources: "[]",
	}); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	trigger := func() restoretestscheduler.Result {
		t.Helper()
		results, err := sched.TriggerNow(ctx, policy.ID)
		if err != nil || len(results) != 1 {
			t.Fatalf("TriggerNow = %+v, %v; want one result", results, err)
		}
		return results[0]
	}

	// Two rounds: the second needs the destination the first one held.
	for _, outcome := range []string{restoretest.StatusPassed, restoretest.StatusSkippedSize} {
		if r := trigger(); r.Err != nil {
			t.Fatalf("restore test not started: %v", r.Err)
		}
		var job *proto.JobAssignment
		select {
		case job = <-received:
		case <-time.After(3 * time.Second):
			t.Fatal("the agent did not receive the restore test")
		}
		if job.Type != proto.JobType_JOB_TYPE_RESTORE_TEST {
			t.Fatalf("job type = %v, want RESTORE_TEST", job.Type)
		}
		agent.reportStatus(t, job.JobId, proto.JobStatus_JOB_STATUS_RUNNING)
		if _, err := agent.client.ReportDestinationStatus(ctx, &proto.DestinationStatusReport{
			JobId: job.JobId, AgentId: agent.agentID, DestinationId: dest.ID.String(),
			Status: outcome, RestoreTest: &proto.RestoreTestResult{Files: 1, Bytes: 10},
		}); err != nil {
			t.Fatalf("ReportDestinationStatus: %v", err)
		}
		agent.reportStatus(t, job.JobId, proto.JobStatus_JOB_STATUS_COMPLETED)
		pollUntil(t, 3*time.Second, func() bool {
			pd, err := policyRepo.GetDestinations(ctx, policy.ID)
			return err == nil && len(pd) == 1 && pd[0].LastRestoreTestStatus == outcome
		})
		pollUntil(t, 3*time.Second, func() bool {
			locks, err := destRepo.ListLocks(ctx, []uuid.UUID{dest.ID})
			return err == nil && len(locks) == 0
		})
	}

	// The agent was replaced by an older version.
	register(false)
	if r := trigger(); r.Err == nil || r.Job != nil {
		t.Errorf("restore test on an agent without the capability = %+v, want it refused", r)
	}
	register(true)
	if r := trigger(); r.Err != nil {
		t.Errorf("restore test after the agent was updated: %v", r.Err)
	}
}
