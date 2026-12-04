package integration_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	grpcserver "github.com/arkeep-io/arkeep/server/internal/grpc"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// selfBackupEnv is a live gRPC server under auto-PKI (the only mode in which
// the self-backup runs) with the self-backup service wired in.
type selfBackupEnv struct {
	ts      *testServer
	svc     *selfbackup.Service
	tempDir string
}

type selfBackupOpts struct {
	streamTimeout time.Duration
	// bulk adds an incompressible file of this size to the data directory,
	// so the archive outgrows the gRPC flow-control windows and a reader
	// that stops reading really stalls the stream.
	bulk int
}

func newSelfBackupEnv(t *testing.T, opts ...selfBackupOpts) *selfBackupEnv {
	t.Helper()
	var o selfBackupOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	dataDir := t.TempDir()
	autoCerts, err := grpcserver.EnsureCerts(dataDir, zap.NewNop())
	if err != nil {
		t.Fatalf("EnsureCerts: %v", err)
	}
	if o.bulk > 0 {
		b := make([]byte, o.bulk)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "bulk.bin"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := &selfBackupEnv{tempDir: t.TempDir()}
	cfg := grpcserver.Config{AutoCerts: autoCerts, ServerBackupStreamTimeout: o.streamTimeout, ServerBackupJobPoll: 50 * time.Millisecond}
	env.ts = newTestServerWithConfig(t, cfg, func(srv *grpcserver.Server, ts *testServer) {
		svc, err := selfbackup.New(ts.settingsRepo, ts.destRepo, ts.jobRepo, ts.agentRepo, ts.agentMgr, selfbackup.Source{
			Driver:             selfbackup.DriverSQLite,
			DB:                 ts.gdb,
			DataDir:            dataDir,
			Version:            "v-test",
			TempDir:            env.tempDir,
			Required:           []string{"grpc/ca.crt", "grpc/ca.key", "grpc/server.crt", "grpc/server.key"},
			AgentIdentityBound: true,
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

// newCertAgent connects to an auto-PKI server with a freshly issued client
// certificate, the way an enrolled agent does.
func newCertAgent(t *testing.T, ts *testServer) *fakeAgent {
	t.Helper()
	certPEM, keyPEM, err := ts.autoCerts.IssueCertificate("arkeep-agent-" + uuid.NewString())
	if err != nil {
		t.Fatalf("IssueCertificate: %v", err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ts.autoCerts.CACertPEM)
	// Fixed flow-control windows: with the default dynamic window the client
	// takes megabytes without reading, so a stalled reader would not stall
	// the server's stream and the cancel and timeout tests would race it.
	conn, err := grpc.NewClient(ts.addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   grpcserver.GRPCServerName,
	})), grpc.WithInitialWindowSize(64<<10), grpc.WithInitialConnWindowSize(64<<10))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &fakeAgent{conn: conn, client: proto.NewAgentServiceClient(conn)}
}

// connectAgent registers an agent (with the server_backup capability when
// capable) and opens its job stream.
func (e *selfBackupEnv) connectAgent(t *testing.T, capable bool) (*fakeAgent, <-chan *proto.JobAssignment) {
	t.Helper()
	a := newCertAgent(t, e.ts)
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
	if _, err := e.svc.EnsureKey(ctx); err != nil {
		t.Fatalf("EnsureKey: %v", err)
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

// fetch reads the whole FetchServerBackup stream as the agent receives it,
// still encrypted.
func fetch(t *testing.T, a *fakeAgent, jobID string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := a.client.FetchServerBackup(ctx, &proto.ServerBackupRequest{AgentId: a.agentID, JobId: jobID})
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return buf.Bytes(), nil
		}
		if err != nil {
			return buf.Bytes(), err
		}
		buf.Write(chunk.Data)
	}
}

// entries decrypts an archive with the keys the server holds (the ones a
// recovery kit carries) and returns the tar entry names.
func (e *selfBackupEnv) entries(t *testing.T, archive []byte) []string {
	t.Helper()
	keys, err := selfbackup.LoadKeyring(context.Background(), e.ts.settingsRepo)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := age.ParseIdentities(strings.NewReader(keys.IdentityFile()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.Decrypt(bytes.NewReader(archive), ids...)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	var names []string
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		names = append(names, strings.TrimSuffix(h.Name, "/"))
	}
}

// readArchive fetches and decrypts, returning the entry names.
func (e *selfBackupEnv) readArchive(t *testing.T, a *fakeAgent, jobID string) ([]string, error) {
	t.Helper()
	b, err := fetch(t, a, jobID)
	if err != nil {
		return nil, err
	}
	return e.entries(t, b), nil
}

// stall opens a fetch and reads nothing after the first chunk, the way a hung
// agent would. It returns a function that drains the stream and reports how
// it ended.
func stall(t *testing.T, a *fakeAgent, jobID string) func() error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	stream, err := a.client.FetchServerBackup(ctx, &proto.ServerBackupRequest{AgentId: a.agentID, JobId: jobID})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	return func() error {
		for {
			if _, err := stream.Recv(); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		}
	}
}

// liveJob inserts a running self-backup job for agentID, as a second one the
// service itself would never start.
func (e *selfBackupEnv) liveJob(t *testing.T, agentID string) *db.Job {
	t.Helper()
	keys, err := e.svc.EnsureKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	params := `{"archive_key":"` + keys[len(keys)-1].Fingerprint() + `"}`
	j := &db.Job{AgentID: uuid.MustParse(agentID), Type: selfbackup.JobType, Status: "running", Params: params}
	if err := e.ts.jobRepo.Create(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	return j
}

func (e *selfBackupEnv) tempLeft(t *testing.T) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(e.tempDir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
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
		KeyTag       string `json:"key_tag"`
		Filename     string `json:"filename"`
		KeepLast     int    `json:"keep_last"`
	}
	if err := json.Unmarshal(a.Payload, &p); err != nil {
		t.Fatal(err)
	}
	keys, err := selfbackup.LoadKeyring(context.Background(), env.ts.settingsRepo)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keyring: %d keys, %v", len(keys), err)
	}
	if want := selfbackup.KeyTagPrefix + keys[0].Fingerprint(); p.KeyTag != want {
		t.Errorf("key tag = %q, want %q", p.KeyTag, want)
	}
	if p.Destination.DestinationID != dest.ID.String() || p.Destination.RepoURL != "/srv/repo" ||
		p.RepoPassword != "test-repo-password" || p.Tag != selfbackup.SnapshotTag ||
		p.Filename != selfbackup.ArchiveFilename || p.KeepLast != 3 {
		t.Errorf("payload = %+v", p)
	}

	// The job is still pending: its agent has not reported it running, so
	// the archive is refused, and the refusal does not use up the one fetch.
	if _, err := fetch(t, agent, a.JobId); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("fetch of a pending job: %v, want FailedPrecondition", err)
	}

	agent.reportStatus(t, a.JobId, proto.JobStatus_JOB_STATUS_RUNNING)
	archive, err := fetch(t, agent, a.JobId)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	// What the agent receives, and so what reaches the repository that every
	// agent with its password can read, is ciphertext.
	for _, clear := range []string{"MANIFEST", "BEGIN CERTIFICATE", "PRIVATE KEY", "SQLite format"} {
		if bytes.Contains(archive, []byte(clear)) {
			t.Errorf("%q is readable in the stream", clear)
		}
	}
	if !bytes.HasPrefix(archive, []byte("age-encryption.org/v1")) {
		t.Errorf("the stream is not an age file")
	}
	names := env.entries(t, archive)
	want := map[string]bool{"arkeep-server/MANIFEST.json": false, "arkeep-server/arkeep.db": false, "arkeep-server/data/grpc/ca.key": false, "arkeep-server/data/grpc": false}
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

	// One fetch per job: a second one, even while the job runs, is refused.
	if _, err := fetch(t, agent, a.JobId); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("second fetch of the same job: %v, want FailedPrecondition", err)
	}
	if left := env.tempLeft(t); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// The snapshot the agent stores is the encrypted archive: it never shows
	// up as an ordinary snapshot to list, download or restore.
	if _, err := agent.client.ReportDestinationStatus(context.Background(), &proto.DestinationStatusReport{
		JobId: a.JobId, AgentId: agent.agentID, DestinationId: dest.ID.String(),
		Status: "succeeded", SnapshotId: "0123456789abcdef",
	}); err != nil {
		t.Fatalf("ReportDestinationStatus: %v", err)
	}
	if _, total, err := env.ts.snapshotRepo.ListByDestination(context.Background(), dest.ID, repositories.ListOptions{Limit: 10}); err != nil || total != 0 {
		t.Errorf("self-backup snapshot recorded: %d rows, %v", total, err)
	}

	agent.reportStatus(t, a.JobId, proto.JobStatus_JOB_STATUS_COMPLETED)
	pollUntil(t, 2*time.Second, func() bool {
		st, err := env.svc.Status(context.Background())
		return err == nil && st.LastStatus == "succeeded" && st.LastSuccessAt != nil && st.LastJobID == a.JobId
	})

	// The job is over: the archive is no longer handed out.
	if _, err := env.readArchive(t, agent, a.JobId); status.Code(err) != codes.FailedPrecondition {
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
			names, err := env.readArchive(t, tt.agent, tt.jobID)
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

// TestFetchServerBackup_OneStreamAndCancel: while one archive streams, another
// job's fetch is refused; cancelling the job closes the stream even though
// its reader has stopped reading; the temporary copy is then removed and the
// next stream may start.
func TestFetchServerBackup_OneStreamAndCancel(t *testing.T) {
	env := newSelfBackupEnv(t, selfBackupOpts{bulk: 8 << 20})
	a1, _ := env.connectAgent(t, true)
	a2, _ := env.connectAgent(t, true)
	j1 := env.liveJob(t, a1.agentID)
	j2 := env.liveJob(t, a2.agentID)
	if _, err := env.svc.EnsureKey(context.Background()); err != nil {
		t.Fatal(err)
	}

	drain := stall(t, a1, j1.ID.String())
	if _, err := fetch(t, a2, j2.ID.String()); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("parallel fetch: %v, want ResourceExhausted", err)
	}

	j1.Status = "cancelled"
	if err := env.ts.jobRepo.Update(context.Background(), j1); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := drain()
	if status.Code(err) != codes.Aborted || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("stream of a cancelled job ended with %v, want Aborted (cancelled)", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the stream took %s to close", d)
	}
	pollUntil(t, 5*time.Second, func() bool { return len(env.tempLeft(t)) == 0 })

	names, err := env.readArchive(t, a2, j2.ID.String())
	if err != nil || len(names) == 0 {
		t.Fatalf("fetch after the first stream closed: %v", err)
	}
}

// TestFetchServerBackup_Deadline: a stream still open at the deadline is cut,
// and the temporary copy removed.
func TestFetchServerBackup_Deadline(t *testing.T) {
	// The deadline covers making the archive too: under a loaded -race run,
	// half a second was sometimes spent before the first chunk. stall waits
	// for that chunk, then the stream sits idle until the deadline.
	const deadline = 2 * time.Second
	env := newSelfBackupEnv(t, selfBackupOpts{bulk: 8 << 20, streamTimeout: deadline})
	a, _ := env.connectAgent(t, true)
	j := env.liveJob(t, a.agentID)
	if _, err := env.svc.EnsureKey(context.Background()); err != nil {
		t.Fatal(err)
	}
	drain := stall(t, a, j.ID.String())
	time.Sleep(deadline + time.Second)
	if err := drain(); status.Code(err) != codes.Aborted || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("stream past its deadline ended with %v, want Aborted (too long)", err)
	}
	pollUntil(t, 5*time.Second, func() bool { return len(env.tempLeft(t)) == 0 })
}

// TestServerBackup_RefusedWithoutCertificateIdentity: with the shared secret
// only (external TLS or insecure mode) the agent ID is whatever the caller
// sends, so the archive is never streamed and no job starts.
func TestServerBackup_RefusedWithoutCertificateIdentity(t *testing.T) {
	var svc *selfbackup.Service
	ts := newTestServer(t, func(srv *grpcserver.Server, ts *testServer) {
		var err error
		svc, err = selfbackup.New(ts.settingsRepo, ts.destRepo, ts.jobRepo, ts.agentRepo, ts.agentMgr, selfbackup.Source{
			Driver: selfbackup.DriverSQLite, DB: ts.gdb, TempDir: t.TempDir(),
		}, zap.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		srv.SetServerBackup(svc)
	})
	a := newFakeAgent(t, ts.addr)
	resp, err := a.client.Register(context.Background(), &proto.RegisterRequest{
		Hostname: "h", Version: "0.0.0-test", Os: "linux", Arch: "amd64",
		Capabilities: &proto.AgentCapabilities{ServerBackup: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.agentID = resp.AgentId
	j := &db.Job{AgentID: uuid.MustParse(a.agentID), Type: selfbackup.JobType, Status: "running"}
	if err := ts.jobRepo.Create(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, a, j.ID.String()); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("fetch without auto-PKI: %v, want FailedPrecondition", err)
	}
	if _, err := svc.TriggerNow(context.Background(), ""); !errors.Is(err, selfbackup.ErrNotReady) {
		t.Errorf("TriggerNow without auto-PKI: %v, want ErrNotReady", err)
	}
	if st, err := svc.Status(context.Background()); err != nil || st.Supported {
		t.Errorf("status without auto-PKI: supported=%v, %v", st.Supported, err)
	}
}

// TestServerBackup_ArchiveKeyOfJob checks that the archive of a job is
// encrypted to the key chosen when the job was created, also when the key is
// rotated before the agent fetches it, and that the archive of a job whose key
// was removed is refused rather than encrypted to another key.
func TestServerBackup_ArchiveKeyOfJob(t *testing.T) {
	env := newSelfBackupEnv(t)
	agent, jobs := env.connectAgent(t, true)
	env.configure(t, agent.agentID)

	job, err := env.svc.TriggerNow(context.Background(), "")
	if err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	receive(t, jobs)
	before, err := selfbackup.LoadKeyring(context.Background(), env.ts.settingsRepo)
	if err != nil || len(before) != 1 {
		t.Fatalf("keyring: %d keys, %v", len(before), err)
	}
	if _, err := env.svc.RotateKey(context.Background()); err != nil {
		t.Fatalf("RotateKey: %v", err)
	}

	agent.reportStatus(t, job.ID.String(), proto.JobStatus_JOB_STATUS_RUNNING)
	archive, err := fetch(t, agent, job.ID.String())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, err := age.Decrypt(bytes.NewReader(archive), before[0].Identity); err != nil {
		t.Errorf("the archive does not open with the key of its job: %v", err)
	}

	// A job that records a key no longer in the keyring gets no archive.
	gone := env.liveJob(t, agent.agentID)
	gone.Params = `{"archive_key":"0000000000000000"}`
	if err := env.ts.gdb.Model(gone).Update("params", gone.Params).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, agent, gone.ID.String()); status.Code(err) != codes.Aborted {
		t.Errorf("fetch with a retired key: %v, want Aborted", err)
	}
}
