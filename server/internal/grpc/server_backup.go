package grpc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// serverBackupJobType is selfbackup.JobType, repeated to keep this package
// free of a dependency on the scheduler.
const serverBackupJobType = "server_backup"

// serverBackupChunkSize bounds each ServerBackupChunk, far below the gRPC
// message limit.
const serverBackupChunkSize = 256 * 1024

// Default limits of the archive stream (Config overrides them).
const (
	// defaultServerBackupStreamTimeout bounds one FetchServerBackup stream
	// when neither Config nor the self-backup settings give a deadline. A
	// stream still open after it is cut: the archive of a healthy server is
	// minutes of work, and a stalled reader must not pin a database copy
	// forever.
	defaultServerBackupStreamTimeout = 4 * time.Hour
	// defaultServerBackupJobPoll is how often an open stream checks that its
	// job is still running, so cancelling the job closes it.
	defaultServerBackupJobPoll = 5 * time.Second
)

// serverBackupGate allows one archive stream at a time, server wide, and one
// fetch per job: each fetch makes a full database copy in the temporary
// directory, so repeated or parallel calls could fill the disk.
type serverBackupGate struct {
	mu      sync.Mutex
	busy    bool
	fetched map[uuid.UUID]bool
}

// acquire claims the stream for jobID, or says why it cannot.
func (g *serverBackupGate) acquire(jobID uuid.UUID) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fetched[jobID] {
		return status.Error(codes.FailedPrecondition, "the archive of this job was already fetched")
	}
	if g.busy {
		return status.Error(codes.ResourceExhausted, "another server self-backup archive is being streamed")
	}
	if g.fetched == nil {
		g.fetched = map[uuid.UUID]bool{}
	}
	g.fetched[jobID] = true
	g.busy = true
	return nil
}

func (g *serverBackupGate) release() {
	g.mu.Lock()
	g.busy = false
	g.mu.Unlock()
}

// FetchServerBackup streams the server's self-backup archive to the agent
// running a self-backup job (ADR 0033). The archive is encrypted with age
// before it leaves the server, and still goes only to the authenticated agent
// the job was given to, only for a job of that type, once per job, only while
// the job is running (the agent reports it running before it fetches, so a
// job still pending was not started by its agent), and only when agent
// identities are bound to
// certificates (auto-PKI): without that the agent_id of the request is
// whatever the caller says.
func (s *Server) FetchServerBackup(req *proto.ServerBackupRequest, stream proto.AgentService_FetchServerBackupServer) error {
	ctx := stream.Context()
	if s.autoCerts == nil {
		return status.Error(codes.FailedPrecondition, "the server self-backup needs agents authenticated by certificate (auto-PKI)")
	}
	agentID, err := s.authenticateAgent(ctx, req.AgentId)
	if err != nil {
		return err
	}
	jobID, err := uuid.Parse(req.JobId)
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid job_id")
	}
	if err := s.authorizeJob(ctx, agentID, jobID); err != nil {
		return err
	}
	job, err := s.jobRepo.GetByID(ctx, jobID)
	if err != nil {
		return status.Error(codes.Internal, "failed to load the job")
	}
	if job.Type != serverBackupJobType {
		s.logger.Warn("rejected a server backup fetch for a job of another type",
			zap.String("job_id", req.JobId), zap.String("agent_id", agentID.String()), zap.String("type", job.Type))
		return status.Error(codes.PermissionDenied, "the job is not a server self-backup")
	}
	if !serverBackupJobLive(job.Status) {
		return status.Error(codes.FailedPrecondition, "the job is not running")
	}
	if s.serverBackup == nil {
		return status.Error(codes.Unavailable, "the server self-backup is not available")
	}
	if err := s.serverBackupGate.acquire(jobID); err != nil {
		s.logger.Warn("refused a server backup fetch", zap.String("job_id", req.JobId), zap.Error(err))
		return err
	}

	timeout := s.serverBackupTimeout
	if timeout <= 0 {
		timeout = s.serverBackup.StreamTimeout(ctx)
	}
	if timeout <= 0 {
		timeout = defaultServerBackupStreamTimeout
	}
	ctx, stop := context.WithTimeoutCause(ctx, timeout, errors.New("the archive stream took too long"))
	defer stop()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go s.watchServerBackupJob(ctx, cancel, jobID)

	// The archive is written from its own goroutine. A reader that stops
	// reading blocks Send on flow control, and Send only gives up when the
	// RPC ends: returning from this handler on a deadline or a cancelled job
	// is what ends it. The goroutine then fails its next Send, removes the
	// temporary copy and only then frees the gate for the next stream.
	done := make(chan error, 1)
	go func() {
		defer s.serverBackupGate.release()
		w := bufio.NewWriterSize(serverBackupWriter{stream}, serverBackupChunkSize)
		err := s.serverBackup.WriteArchive(ctx, jobID, w)
		if err == nil {
			err = w.Flush()
		}
		done <- err
	}()
	var werr error
	select {
	case werr = <-done:
	case <-ctx.Done():
		werr = ctx.Err()
	}
	if werr != nil {
		if cause := context.Cause(ctx); cause != nil {
			werr = cause
		}
		s.logger.Warn("server backup archive failed", zap.String("job_id", req.JobId), zap.Error(werr))
		return status.Error(codes.Aborted, "failed to produce the server backup: "+werr.Error())
	}
	s.logger.Info("server backup archive sent", zap.String("job_id", req.JobId), zap.String("agent_id", agentID.String()))
	return nil
}

// serverBackupJobLive reports whether an archive may be streamed for a job in
// this status: only while it runs. A pending job has not been started by its
// agent yet, and the agent reports "running" before it opens the stream.
func serverBackupJobLive(status string) bool {
	return status == "running"
}

// watchServerBackupJob cancels the stream as soon as its job is no longer
// running (cancelled from the GUI, failed, interrupted).
func (s *Server) watchServerBackupJob(ctx context.Context, cancel context.CancelCauseFunc, jobID uuid.UUID) {
	poll := s.serverBackupPoll
	if poll <= 0 {
		poll = defaultServerBackupJobPoll
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			job, err := s.jobRepo.GetByID(ctx, jobID)
			if err == nil && !serverBackupJobLive(job.Status) {
				cancel(fmt.Errorf("the job was %s", job.Status))
				return
			}
		}
	}
}

// serverBackupWriter sends everything written to it as ServerBackupChunk
// messages of at most serverBackupChunkSize bytes.
type serverBackupWriter struct {
	stream proto.AgentService_FetchServerBackupServer
}

func (w serverBackupWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), serverBackupChunkSize)
		if err := w.stream.Send(&proto.ServerBackupChunk{Data: p[:n]}); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}
