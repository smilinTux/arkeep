package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
)

// serverBackupPayload is the JSON payload of a JOB_TYPE_SERVER_BACKUP job. It
// must match jobPayload in server/internal/selfbackup field for field.
type serverBackupPayload struct {
	Destination  destinationPayload `json:"destination"`
	RepoPassword string             `json:"repo_password"`
	Tag          string             `json:"tag"`
	// KeyTag names the archive key the archive is encrypted to; it is added
	// to the snapshot next to Tag. Forget is scoped by Tag alone.
	KeyTag     string `json:"key_tag"`
	Filename   string `json:"filename"`
	KeepLast   int    `json:"keep_last"`
	SkipForget bool   `json:"skip_forget"`
}

// ServerBackupOpener opens the server's self-backup archive of a job (the
// FetchServerBackup stream). The connection manager implements it next to
// StatusReporter; a reporter without it cannot run self-backups.
type ServerBackupOpener interface {
	OpenServerBackup(ctx context.Context, jobID string) (io.ReadCloser, error)
}

// executeServerBackup backs up the Arkeep server (ADR 0033): it streams the
// archive the server produces straight into restic, without a temporary file
// on this host, then forgets all but the newest KeepLast self-backups.
func (e *Executor) executeServerBackup(ctx context.Context, job JobAssignment, sink LogSink, reporter StatusReporter) {
	log := func(level, msg string) {
		sink.SendLog(job.JobID, level, msg)
		switch level {
		case "error":
			e.logger.Error(msg, zap.String("job_id", job.JobID))
		case "warn":
			e.logger.Warn(msg, zap.String("job_id", job.JobID))
		default:
			e.logger.Info(msg, zap.String("job_id", job.JobID))
		}
	}

	var payload serverBackupPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		msg := fmt.Sprintf("failed to deserialize server backup payload: %v", err)
		log("error", msg)
		reporter.ReportStatus(job.JobID, "failed", msg)
		return
	}
	destID := payload.Destination.DestinationID
	startedAt := time.Now().UTC()

	fail := func(msg string) {
		log("error", msg)
		reporter.ReportDestinationResult(job.JobID, destID, "failed", "", startedAt, nil, 0, msg)
		reporter.ReportStatus(job.JobID, "failed", msg)
	}

	opener, ok := reporter.(ServerBackupOpener)
	if !ok {
		fail("this agent cannot fetch the server backup")
		return
	}
	if payload.Tag == "" || payload.Filename == "" {
		fail("the server backup payload has no tag or file name")
		return
	}

	reporter.ReportStatus(job.JobID, "running", "starting server self-backup")
	log("info", fmt.Sprintf("server self-backup started to destination %s", destID))

	repoURL := payload.Destination.RepoURL
	if restic.DestinationType(payload.Destination.Type) == restic.DestLocal {
		repoURL = translateLocalPath(repoURL, e.dockerHostRoot)
	}
	d := restic.Destination{
		Type:      restic.DestinationType(payload.Destination.Type),
		RepoURL:   repoURL,
		Password:  payload.RepoPassword,
		Env:       payload.Destination.Env,
		MustExist: payload.Destination.RepoMustExist,
	}

	archive, err := opener.OpenServerBackup(ctx, job.JobID)
	if err != nil {
		fail(fmt.Sprintf("could not fetch the server backup: %v", err))
		return
	}
	defer func() { _ = archive.Close() }()

	result, err := e.wrapper.BackupFromReader(ctx, d, restic.ReaderBackupOptions{
		Filename: payload.Filename,
		Tags:     serverBackupTags(payload),
		Host:     e.hostname,
	}, archive, nil)
	if ctx.Err() != nil {
		reporter.ReportDestinationResult(job.JobID, destID, "failed", "", startedAt, nil, 0, "server self-backup cancelled: "+cancelReason(ctx))
		log("warn", "server self-backup cancelled: "+cancelReason(ctx))
		reporter.ReportStatus(job.JobID, "cancelled", cancelReason(ctx))
		return
	}
	if err == nil && result.SnapshotID == "" {
		err = errors.New("restic reported no snapshot")
	}
	if err != nil {
		fail(fmt.Sprintf("server self-backup failed: %v", err))
		return
	}
	log("info", fmt.Sprintf("server self-backup stored as snapshot %s (%s, tag %s)", result.SnapshotID, payload.Filename, payload.Tag))

	// The new snapshot is safe; a failed forget only leaves an extra copy.
	if payload.SkipForget {
		log("info", "older server self-backups are kept: the destination is append-only")
	} else if err := e.wrapper.ForgetKeepLast(ctx, d, payload.Tag, payload.KeepLast); err != nil {
		log("warn", fmt.Sprintf("could not forget older server self-backups: %v", err))
	} else {
		log("info", fmt.Sprintf("kept the newest %d server self-backup(s)", payload.KeepLast))
	}

	// Drop the server's records of the self-backups just forgotten.
	listedAt := time.Now().UTC()
	if snaps, listErr := e.wrapper.Snapshots(ctx, d); listErr != nil {
		log("warn", fmt.Sprintf("could not list snapshots for destination %s: %v", destID, listErr))
	} else if liveIDs := liveSnapshotIDs(snaps); len(liveIDs) > 0 {
		reporter.ReportSnapshotReconcile(job.JobID, destID, liveIDs, listedAt, 0)
	}

	reporter.ReportDestinationResult(job.JobID, destID, "succeeded", result.SnapshotID, startedAt, &result.Summary, 0, "")
	reporter.ReportStatus(job.JobID, "succeeded", "server self-backup stored as snapshot "+result.SnapshotID)
}

// serverBackupTags are the tags of the self-backup snapshot: the self-backup
// tag and, when the server sent one, the tag of the archive key.
func serverBackupTags(p serverBackupPayload) []string {
	if p.KeyTag == "" || p.KeyTag == p.Tag {
		return []string{p.Tag}
	}
	return []string{p.Tag, p.KeyTag}
}
