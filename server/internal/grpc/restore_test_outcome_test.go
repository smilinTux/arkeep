package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/healthcheck"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/restoretestscheduler"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// recordingNotifier records which notification a job ended with.
type recordingNotifier struct {
	notification.Service
	got []string
}

func (n *recordingNotifier) NotifyJobSucceeded(_ context.Context, job notification.JobSubject) error {
	n.got = append(n.got, "succeeded "+job.DestinationName)
	return nil
}

func (n *recordingNotifier) NotifyJobFailed(_ context.Context, job notification.JobSubject, errMsg string) error {
	n.got = append(n.got, "failed "+job.DestinationName+": "+errMsg)
	return nil
}

func (n *recordingNotifier) NotifyRestoreTestIncomplete(_ context.Context, job notification.JobSubject, reason string) error {
	n.got = append(n.got, "incomplete "+job.DestinationName+": "+reason)
	return nil
}

// TestRestoreTestReport follows the reports of a restore test: what the agent
// says about the destination is stored with the job and on the policy, pinged
// and notified.
func TestRestoreTestReport(t *testing.T) {
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	const none = "" // the agent reported no result
	for _, tt := range []struct {
		name        string
		report      string
		jobStatus   proto.JobStatus
		destStatus  string // of the job's destination
		outcome     string // recorded on the policy, "" for nothing
		initialized bool   // the test proves that the repository exists
		ping        string
		notify      string
	}{
		{"passed", restoretest.StatusPassed, proto.JobStatus_JOB_STATUS_COMPLETED, "succeeded", restoretest.StatusPassed, true, "/hc", "succeeded nas"},
		{"too large", restoretest.StatusSkippedSize, proto.JobStatus_JOB_STATUS_COMPLETED, "succeeded", restoretest.StatusSkippedSize, true, "/hc/fail", "incomplete nas: why"},
		{"no space", restoretest.StatusSkippedDisk, proto.JobStatus_JOB_STATUS_COMPLETED, "succeeded", restoretest.StatusSkippedDisk, true, "/hc/fail", "incomplete nas: why"},
		{"failed", restoretest.StatusFailed, proto.JobStatus_JOB_STATUS_FAILED, "failed", restoretest.StatusFailed, false, "/hc/fail", "failed nas: message"},
		{"unknown outcome", "something new", proto.JobStatus_JOB_STATUS_COMPLETED, "failed", restoretest.StatusFailed, false, "/hc/fail", "incomplete nas: why"},
		{"no result", none, proto.JobStatus_JOB_STATUS_COMPLETED, "pending", restoretest.StatusFailed, false, "/hc/fail", "incomplete nas: the agent did not report a result"},
		{"cancelled", none, proto.JobStatus_JOB_STATUS_CANCELLED, "pending", none, false, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			gdb := dbtest.New(t)
			agents := repositories.NewAgentRepository(gdb)
			jobs := repositories.NewJobRepository(gdb)
			policies := repositories.NewPolicyRepository(gdb)
			dests := repositories.NewDestinationRepository(gdb)
			notifier := &recordingNotifier{}

			var mu sync.Mutex
			var pings []string
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				pings = append(pings, r.URL.Path)
			}))
			t.Cleanup(srv.Close)
			s := New(Config{}, nil, agents, jobs, nil, policies, dests, websocket.NewHub(), zap.NewNop())
			s.notifSvc = notifier
			s.pinger = healthcheck.NewPinger(jobs, policies, dests, zap.NewNop())

			agent := &db.Agent{Name: "a", Status: "online"}
			if err := agents.Create(ctx, agent); err != nil {
				t.Fatalf("create agent: %v", err)
			}
			policy := &db.Policy{Name: "nightly", AgentID: agent.ID, Schedule: "@daily", Sources: "[]", Enabled: true,
				RestoreTestMode: restoretest.ModeRestore, RestoreTestHealthcheckURL: srv.URL + "/hc"}
			if err := policies.Create(ctx, policy); err != nil {
				t.Fatalf("create policy: %v", err)
			}
			dest := &db.Destination{Name: "nas", Type: "local", Config: "{}", Enabled: true}
			if err := dests.Create(ctx, dest); err != nil {
				t.Fatalf("create destination: %v", err)
			}
			if err := policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
				t.Fatalf("attach destination: %v", err)
			}
			params, err := json.Marshal(restoretestscheduler.Params{Mode: restoretest.ModeRestore, MaxBytes: restoretest.DefaultMaxBytes})
			if err != nil {
				t.Fatal(err)
			}
			job := &db.Job{PolicyID: &policy.ID, AgentID: agent.ID, Type: db.JobTypeRestoreTest, Status: "running", Params: string(params)}
			if err := jobs.Create(ctx, job); err != nil {
				t.Fatalf("create job: %v", err)
			}
			if err := jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: dest.ID, Status: "pending"}); err != nil {
				t.Fatalf("create job destination: %v", err)
			}

			if tt.report != none {
				reason := "why"
				if tt.report == restoretest.StatusPassed {
					reason = ""
				}
				if _, err := s.ReportDestinationStatus(ctx, &proto.DestinationStatusReport{
					JobId: job.ID.String(), AgentId: agent.ID.String(), DestinationId: dest.ID.String(),
					Status: tt.report, Error: reason, RestoreTest: &proto.RestoreTestResult{Files: 7, Bytes: 4096},
				}); err != nil {
					t.Fatalf("ReportDestinationStatus: %v", err)
				}
			}
			// The goroutines of the final report, run here in turn.
			final := map[proto.JobStatus]string{
				proto.JobStatus_JOB_STATUS_COMPLETED: "succeeded",
				proto.JobStatus_JOB_STATUS_FAILED:    "failed",
				proto.JobStatus_JOB_STATUS_CANCELLED: "cancelled",
			}[tt.jobStatus]
			if err := jobs.UpdateStatus(ctx, job.ID, final, nil, nil, ""); err != nil {
				t.Fatalf("UpdateStatus: %v", err)
			}
			if final != "cancelled" { // as ReportJobStatus does
				s.recordRestoreTestOutcome(ctx, job.ID, "message", time.Now().UTC())
			}
			s.notifyJobTerminal(ctx, job.ID, tt.jobStatus, "message")

			jd, err := jobs.ListDestinationsByJob(ctx, job.ID)
			if err != nil || len(jd) != 1 {
				t.Fatalf("ListDestinationsByJob = %+v, %v", jd, err)
			}
			if jd[0].Status != tt.destStatus {
				t.Errorf("destination status = %q, want %q", jd[0].Status, tt.destStatus)
			}
			if tt.report != none && (jd[0].RestoreTestStatus != tt.outcome || jd[0].RestoreTestFiles != 7 || jd[0].RestoreTestBytes != 4096) {
				t.Errorf("result = %q, %d files, %d bytes; want %q, 7, 4096", jd[0].RestoreTestStatus, jd[0].RestoreTestFiles, jd[0].RestoreTestBytes, tt.outcome)
			}
			pd, err := policies.GetDestinations(ctx, policy.ID)
			if err != nil || len(pd) != 1 {
				t.Fatalf("GetDestinations = %+v, %v", pd, err)
			}
			if pd[0].LastRestoreTestStatus != tt.outcome || (pd[0].LastRestoreTestPassedAt != nil) != (tt.outcome == restoretest.StatusPassed) {
				t.Errorf("policy = %q, passed at %v; want %q", pd[0].LastRestoreTestStatus, pd[0].LastRestoreTestPassedAt, tt.outcome)
			}
			if got, err := dests.GetByID(ctx, dest.ID); err != nil || (got.RepoInitializedAt != nil) != tt.initialized {
				t.Errorf("repository known to exist = %v (%v), want %v", got.RepoInitializedAt != nil, err, tt.initialized)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(pings) > 1 || (len(pings) == 1) != (tt.ping != "") || (len(pings) == 1 && pings[0] != tt.ping) {
				t.Errorf("pings = %q, want %q", pings, tt.ping)
			}
			if len(notifier.got) > 1 || (len(notifier.got) == 1) != (tt.notify != "") || (len(notifier.got) == 1 && notifier.got[0] != tt.notify) {
				t.Errorf("notifications = %q, want %q", notifier.got, tt.notify)
			}
		})
	}
}

// TestRecordRestoreTestOutcome_Ignores: other jobs, and a test of a repository
// that was replaced since it was created, leave the policy alone.
func TestRecordRestoreTestOutcome_Ignores(t *testing.T) {
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	ctx := context.Background()
	gdb := dbtest.New(t)
	agents := repositories.NewAgentRepository(gdb)
	jobs := repositories.NewJobRepository(gdb)
	policies := repositories.NewPolicyRepository(gdb)
	dests := repositories.NewDestinationRepository(gdb)
	s := New(Config{}, nil, agents, jobs, nil, policies, dests, nil, zap.NewNop())

	agent := &db.Agent{Name: "a"}
	if err := agents.Create(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	policy := &db.Policy{Name: "p", AgentID: agent.ID, Schedule: "@daily", Sources: "[]"}
	if err := policies.Create(ctx, policy); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	dest := &db.Destination{Name: "d", Type: "local", Config: "{}", Enabled: true}
	if err := dests.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	if err := policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: dest.ID}); err != nil {
		t.Fatalf("attach destination: %v", err)
	}
	if err := dests.ResetRepoInitialized(ctx, dest.ID); err != nil {
		t.Fatalf("ResetRepoInitialized: %v", err)
	}
	finish := func(jobType string, policyID *uuid.UUID, jobStatus, params string) {
		t.Helper()
		job := &db.Job{PolicyID: policyID, AgentID: agent.ID, Type: jobType, Status: jobStatus, Params: params}
		if err := jobs.Create(ctx, job); err != nil {
			t.Fatalf("create job: %v", err)
		}
		if err := jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: dest.ID, Status: "succeeded", RestoreTestStatus: restoretest.StatusPassed}); err != nil {
			t.Fatalf("create job destination: %v", err)
		}
		s.recordRestoreTestOutcome(ctx, job.ID, "", time.Now().UTC())
	}
	status := func() string {
		t.Helper()
		pd, err := policies.GetDestinations(ctx, policy.ID)
		if err != nil || len(pd) != 1 {
			t.Fatalf("GetDestinations = %+v, %v", pd, err)
		}
		return pd[0].LastRestoreTestStatus
	}
	const current = `{"mode":"restore","max_bytes":1024,"repo_epoch":1}`
	finish("backup", &policy.ID, "succeeded", current)
	finish(db.JobTypeRestoreTest, nil, "succeeded", current)
	finish(db.JobTypeRestoreTest, &policy.ID, "succeeded", "")
	finish(db.JobTypeRestoreTest, &policy.ID, "succeeded", `{"mode":"restore","max_bytes":1024}`) // the replaced repository
	if got := status(); got != "" {
		t.Errorf("recorded %q, want nothing", got)
	}
	finish(db.JobTypeRestoreTest, &policy.ID, "succeeded", current)
	if got := status(); got != restoretest.StatusPassed {
		t.Errorf("recorded %q for a test of the current repository, want passed", got)
	}
	// A job that failed as a whole is not a pass, whatever its destination says.
	finish(db.JobTypeRestoreTest, &policy.ID, "failed", current)
	if got := status(); got != restoretest.StatusFailed {
		t.Errorf("recorded %q for a failed job, want failed", got)
	}
}
