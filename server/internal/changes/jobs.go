// Package changes tells connected GUI clients that objects changed, so the
// pages showing them refresh themselves instead of polling. Repositories are
// wrapped in decorators that publish a websocket.MsgChange on the topic of
// its type (websocket.ChangeTopic) after every successful write: every write goes
// through the repository, whatever package makes it, so none can forget to
// publish. The transactions are inside the repository methods, so a client
// that refreshes on the event reads the committed state.
package changes

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
)

// Publisher sends a message to the clients subscribed to a topic.
// Satisfied by *websocket.Hub, whose Publish never blocks: a slow client
// loses the message instead of holding up the write.
type Publisher interface {
	Publish(topic string, msg websocket.Message)
}

// jobRepository publishes a "jobs" change after each successful write of
// the JobRepository it wraps. Reads go straight to the wrapped repository.
// Job logs are not announced: they do not change the job lists, and the job
// page receives them as job.log messages on job:<id>.
//
// A change of a server self-backup job goes to admins only, on the admin
// changes topic: its ID would let any other client subscribe to job:<id>,
// and the job is the server's own backup (ADR 0100).
type jobRepository struct {
	repositories.JobRepository
	notifier
	admin notifier

	mu sync.Mutex
	// serverBackup remembers, per job ID seen, whether it is a server
	// self-backup job, so a write by ID does not read the job every time.
	serverBackup map[uuid.UUID]bool
}

// serverBackupJobType is selfbackup.JobType (a test checks they agree; the
// selfbackup package is not imported here to keep this package a leaf).
const serverBackupJobType = "server_backup"

// maxKnownJobs bounds the job type cache: it is emptied when it grows past
// this, and refilled one read at a time.
const maxKnownJobs = 4096

// NewJobRepository wraps jobs so that its writes publish a "jobs" change on
// pub.
func NewJobRepository(jobs repositories.JobRepository, pub Publisher) repositories.JobRepository {
	return &jobRepository{
		JobRepository: jobs,
		notifier:      newNotifier(pub, websocket.ChangeTypeJobs),
		admin:         notifier{pub: pub, changeType: websocket.ChangeTypeJobs, topic: websocket.AdminChangesTopic},
		serverBackup:  map[uuid.UUID]bool{},
	}
}

func (r *jobRepository) remember(id uuid.UUID, isServerBackup bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.serverBackup) >= maxKnownJobs {
		clear(r.serverBackup)
	}
	r.serverBackup[id] = isServerBackup
}

// isServerBackup reports whether id is a server self-backup job. A job that
// cannot be read counts as one: its change then reaches admins only.
func (r *jobRepository) isServerBackup(id uuid.UUID) bool {
	r.mu.Lock()
	known, ok := r.serverBackup[id]
	r.mu.Unlock()
	if ok {
		return known
	}
	job, err := r.GetByID(context.Background(), id)
	if err != nil {
		return true
	}
	r.remember(id, job.Type == serverBackupJobType)
	return job.Type == serverBackupJobType
}

// IsServerBackup reports whether id is a server self-backup job, from the
// type cache the job changes use, so other publishers of a job ID can route
// it the same way. A job that cannot be read counts as one.
func (r *jobRepository) IsServerBackup(id uuid.UUID) bool {
	return r.isServerBackup(id)
}

// after publishes a change of the job id when err is nil, on the admin
// topic for a server self-backup job. It shadows notifier.after.
func (r *jobRepository) after(id uuid.UUID, err error) error {
	if err != nil {
		return err
	}
	if id != uuid.Nil && r.isServerBackup(id) {
		r.admin.changed(id)
	} else {
		r.changed(id)
	}
	return nil
}

func (r *jobRepository) Create(ctx context.Context, job *db.Job) error {
	err := r.JobRepository.Create(ctx, job)
	if err == nil {
		r.remember(job.ID, job.Type == serverBackupJobType)
	}
	return r.after(job.ID, err)
}

func (r *jobRepository) Update(ctx context.Context, job *db.Job) error {
	err := r.JobRepository.Update(ctx, job)
	if err == nil {
		r.remember(job.ID, job.Type == serverBackupJobType)
	}
	return r.after(job.ID, err)
}

func (r *jobRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string, startedAt *time.Time, endedAt *time.Time, errMsg string) error {
	return r.after(id, r.JobRepository.UpdateStatus(ctx, id, status, startedAt, endedAt, errMsg))
}

func (r *jobRepository) MarkRunningJobsInterruptedForAgent(ctx context.Context, agentID uuid.UUID, errMsg string) (int64, error) {
	return r.afterBulk(r.JobRepository.MarkRunningJobsInterruptedForAgent(ctx, agentID, errMsg))
}

func (r *jobRepository) MarkRunningJobsInterrupted(ctx context.Context, errMsg string) (int64, error) {
	return r.afterBulk(r.JobRepository.MarkRunningJobsInterrupted(ctx, errMsg))
}

func (r *jobRepository) MarkResumeExhausted(ctx context.Context, id uuid.UUID, errMsg string) error {
	return r.after(id, r.JobRepository.MarkResumeExhausted(ctx, id, errMsg))
}

func (r *jobRepository) CreateDestination(ctx context.Context, jd *db.JobDestination) error {
	err := r.JobRepository.CreateDestination(ctx, jd)
	return r.after(jd.JobID, err)
}

func (r *jobRepository) UpdateDestinationStatus(ctx context.Context, jobID uuid.UUID, destID uuid.UUID, status string, startedAt *time.Time, endedAt *time.Time, snapshotID string, sizeBytes int64, errMsg string) error {
	return r.after(jobID, r.JobRepository.UpdateDestinationStatus(ctx, jobID, destID, status, startedAt, endedAt, snapshotID, sizeBytes, errMsg))
}

func (r *jobRepository) SetDestinationRestoreTest(ctx context.Context, jobID, destID uuid.UUID, outcome string, files, bytes int64) error {
	return r.after(jobID, r.JobRepository.SetDestinationRestoreTest(ctx, jobID, destID, outcome, files, bytes))
}

func (r *jobRepository) UpsertDestinationCommandResult(ctx context.Context, jobID, destID uuid.UUID, sourceName, status string, startedAt, endedAt *time.Time, snapshotID string, sizeBytes int64, errMsg string) error {
	return r.after(jobID, r.JobRepository.UpsertDestinationCommandResult(ctx, jobID, destID, sourceName, status, startedAt, endedAt, snapshotID, sizeBytes, errMsg))
}

func (r *jobRepository) CreateRetentionTag(ctx context.Context, t *db.JobRetentionTag) error {
	err := r.JobRepository.CreateRetentionTag(ctx, t)
	return r.after(t.JobID, err)
}

func (r *jobRepository) UpdateRetentionTagStatus(ctx context.Context, jobID, destID uuid.UUID, tag, status string, startedAt, endedAt *time.Time, errMsg string) error {
	return r.after(jobID, r.JobRepository.UpdateRetentionTagStatus(ctx, jobID, destID, tag, status, startedAt, endedAt, errMsg))
}
