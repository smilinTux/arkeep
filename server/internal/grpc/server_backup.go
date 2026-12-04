package grpc

import (
	"bufio"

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

// FetchServerBackup streams the server's self-backup archive to the agent
// running a self-backup job (ADR 0033). The archive holds the database and the
// data directory with the CA key, so it goes only to the authenticated agent
// the job was given to, only for a job of that type, and only while the job is
// pending or running: a finished or foreign job gets nothing.
func (s *Server) FetchServerBackup(req *proto.ServerBackupRequest, stream proto.AgentService_FetchServerBackupServer) error {
	ctx := stream.Context()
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
	if job.Status != "pending" && job.Status != "running" {
		return status.Error(codes.FailedPrecondition, "the job is not running")
	}
	if s.serverBackup == nil {
		return status.Error(codes.Unavailable, "the server self-backup is not available")
	}

	w := bufio.NewWriterSize(serverBackupWriter{stream}, serverBackupChunkSize)
	if err := s.serverBackup.WriteArchive(ctx, w); err != nil {
		s.logger.Warn("server backup archive failed", zap.String("job_id", req.JobId), zap.Error(err))
		return status.Error(codes.Internal, "failed to produce the server backup: "+err.Error())
	}
	if err := w.Flush(); err != nil {
		return err
	}
	s.logger.Info("server backup archive sent", zap.String("job_id", req.JobId), zap.String("agent_id", agentID.String()))
	return nil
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
