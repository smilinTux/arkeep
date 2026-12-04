package integration_test

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	grpcserver "github.com/arkeep-io/arkeep/server/internal/grpc"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// selfBackupEnv is a live gRPC server with the self-backup service wired in.
type selfBackupEnv struct {
	ts  *testServer
	svc *selfbackup.Service
}

func newSelfBackupEnv(t *testing.T) *selfBackupEnv {
	t.Helper()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "ca.key"), []byte("test-ca"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := &selfBackupEnv{}
	env.ts = newTestServer(t, func(srv *grpcserver.Server, ts *testServer) {
		svc, err := selfbackup.New(ts.settingsRepo, ts.destRepo, ts.jobRepo, ts.agentRepo, ts.agentMgr, selfbackup.Source{
			Driver:  selfbackup.DriverSQLite,
			DB:      ts.gdb,
			DataDir: dataDir,
			Version: "v-test",
			TempDir: t.TempDir(),
		}, zap.NewNop())
		if err != nil {
			t.Fatalf("selfbackup.New: %v", err)
		}
		q := destqueue.New(ts.jobRepo, ts.destRepo, ts.settingsRepo, ts.agentMgr, zap.NewNop())
		svc.SetQueue(q)
		q.RegisterStarter(selfbackup.JobType, svc)
		srv.SetServerBackup(svc)
		env.svc = svc
	})
	return env
}

// connectAgent registers an agent (with the server_backup capability when
// capable) and opens its job stream.
func (e *selfBackupEnv) connectAgent(t *testing.T, capable bool) (*fakeAgent, <-chan *proto.JobAssignment) {
	t.Helper()
	a := newFakeAgent(t, e.ts.addr)
	resp, err := a.client.Register(context.Background(), &proto.RegisterRequest{
		Hostname:     "self-backup-agent",
		Version:      "0.0.0-test",
		Os:           "linux",
		Arch:         "amd64",
		Capabilities: &proto.AgentCapabilities{ServerBackup: capable},
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	a.agentID = resp.AgentId
	jobs, cancel := a.openStream(t)
	t.Cleanup(cancel)
	pollUntil(t, 2*time.Second, func() bool { return e.ts.agentMgr.IsConnected(a.agentID) })
	return a, jobs
}

// configure creates a destination maintained by agentID and enables the
// self-backup to it.
func (e *selfBackupEnv) configure(t *testing.T, agentID string) *db.Destination {
	t.Helper()
	ctx := context.Background()
	id := uuid.MustParse(agentID)
	dest := &db.Destination{
		Name:             "self-backup-dest",
		Type:             "local",
		Config:           `{"path":"/srv/repo"}`,
		Enabled:          true,
		RepoPassword:     db.EncryptedString("test-repo-password"),
		RetentionAgentID: &id,
	}
	if err := e.ts.destRepo.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	if _, err := selfbackup.SaveSettings(ctx, e.ts.settingsRepo, selfbackup.Settings{
		Enabled: true, DestinationID: &dest.ID, Schedule: "0 3 * * *", KeepLast: 3,
	}, time.Now()); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return dest
}

func receive(t *testing.T, ch <-chan *proto.JobAssignment) *proto.JobAssignment {
	t.Helper()
	select {
	case a := <-ch:
		return a
	case <-time.After(3 * time.Second):
		t.Fatal("no job assignment received")
		return nil
	}
}

// readArchive reads the whole FetchServerBackup stream and returns the names
// of the tar entries.
func readArchive(t *testing.T, a *fakeAgent, jobID string) ([]string, error) {
	t.Helper()
	stream, err := a.client.FetchServerBackup(context.Background(), &proto.ServerBackupRequest{AgentId: a.agentID, JobId: jobID})
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		for {
			chunk, err := stream.Recv()
			if errors.Is(err, io.EOF) {
				_ = pw.Close()
				return
			}
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			if _, err := pw.Write(chunk.Data); err != nil {
				return
			}
		}
	}()
	var names []string
	tr := tar.NewReader(pr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		if err != nil {
			return names, err
		}
		names = append(names, h.Name)
	}
}

// TestServerBackup_EndToEnd runs a self-backup through the real service and
// gRPC server: the maintenance agent receives a JOB_TYPE_SERVER_BACKUP with
// the repository password, fetches a complete archive, reports success, and
// the outcome is recorded for the dashboard.
func TestServerBackup_EndToEnd(t *testing.T) {
	env := newSelfBackupEnv(t)
	agent, jobs := env.connectAgent(t, true)
	dest := env.configure(t, agent.agentID)

	job, err := env.svc.TriggerNow(context.Background(), "admin@example.com")
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	a := receive(t, jobs)
	if a.Type != proto.JobType_JOB_TYPE_SERVER_BACKUP || a.JobId != job.ID.String() {
		t.Fatalf("assignment = %v %s, want JOB_TYPE_SERVER_BACKUP %s", a.Type, a.JobId, job.ID)
	}
	var p struct {
		Destination struct {
			DestinationID string `json:"destination_id"`
			RepoURL       string `json:"repo_url"`
		} `json:"destination"`
		RepoPassword string `json:"repo_password"`
		Tag          string `json:"tag"`
		Filename     string `json:"filename"`
		KeepLast     int    `json:"keep_last"`
	}
	if err := json.Unmarshal(a.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Destination.DestinationID != dest.ID.String() || p.Destination.RepoURL != "/srv/repo" ||
		p.RepoPassword != "test-repo-password" || p.Tag != selfbackup.SnapshotTag ||
		p.Filename != selfbackup.ArchiveFilename || p.KeepLast != 3 {
		t.Errorf("payload = %+v", p)
	}

	agent.reportStatus(t, a.JobId, proto.JobStatus_JOB_STATUS_RUNNING)
	names, err := readArchive(t, agent, a.JobId)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	want := map[string]bool{"arkeep-server/MANIFEST.json": false, "arkeep-server/arkeep.db": false, "arkeep-server/data/ca.key": false}
	for _, n := range names {
		if _, ok := want[n]; ok {
			want[n] = true
		}
	}
	for n, seen := range want {
		if !seen {
			t.Errorf("archive has no %s (got %v)", n, names)
		}
	}

	agent.reportStatus(t, a.JobId, proto.JobStatus_JOB_STATUS_COMPLETED)
	pollUntil(t, 2*time.Second, func() bool {
		st, err := env.svc.Status(context.Background())
		return err == nil && st.LastStatus == "succeeded" && st.LastSuccessAt != nil && st.LastJobID == a.JobId
	})

	// The job is over: the archive is no longer handed out.
	if _, err := readArchive(t, agent, a.JobId); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("fetch after the job ended: %v, want FailedPrecondition", err)
	}
}

// TestFetchServerBackup_Refused checks that the archive, which holds the CA
// key, goes to no one but the agent running a live self-backup job.
func TestFetchServerBackup_Refused(t *testing.T) {
	env := newSelfBackupEnv(t)
	owner, jobs := env.connectAgent(t, true)
	other, _ := env.connectAgent(t, true)
	env.configure(t, owner.agentID)

	job, err := env.svc.TriggerNow(context.Background(), "")
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	receive(t, jobs)

	backupJob := createIntegrationJob(t, env.ts, uuid.MustParse(owner.agentID))

	tests := []struct {
		name  string
		agent *fakeAgent
		jobID string
		want  codes.Code
	}{
		{"another agent", other, job.ID.String(), codes.PermissionDenied},
		{"a backup job of the same agent", owner, backupJob.ID.String(), codes.PermissionDenied},
		{"an unknown job", owner, uuid.NewString(), codes.NotFound},
		{"an invalid job id", owner, "not-a-uuid", codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			names, err := readArchive(t, tt.agent, tt.jobID)
			if status.Code(err) != tt.want {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if len(names) != 0 {
				t.Errorf("received archive entries %v", names)
			}
		})
	}
}

// TestServerBackup_RefusesAgentWithoutCapability checks that an agent too old
// to run the job never receives it.
func TestServerBackup_RefusesAgentWithoutCapability(t *testing.T) {
	env := newSelfBackupEnv(t)
	agent, jobs := env.connectAgent(t, false)
	env.configure(t, agent.agentID)

	if _, err := env.svc.TriggerNow(context.Background(), ""); !errors.Is(err, selfbackup.ErrNotReady) {
		t.Fatalf("TriggerNow = %v, want ErrNotReady", err)
	}
	select {
	case a := <-jobs:
		t.Fatalf("the agent received %v", a.Type)
	case <-time.After(200 * time.Millisecond):
	}
}
