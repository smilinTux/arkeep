// Package selfbackup backs up the Arkeep server itself (ADR 0033).
//
// On its schedule, the service creates a "server_backup" job for the
// configured destination and dispatches it as JOB_TYPE_SERVER_BACKUP to the
// destination's maintenance agent, the same agent that runs its retention and
// checks. The agent opens the FetchServerBackup stream, receives a tar archive
// of a consistent database dump plus the data directory (WriteArchive), and
// stores it with restic as one stdin snapshot tagged SnapshotTag, and with the
// fingerprint of its archive key (KeyTagPrefix), in the destination's own
// repository. It then forgets all but the newest KeepLast of the snapshots
// tagged SnapshotTag.
//
// The archive is encrypted with age on the server, to the newest X25519 key of
// the self-backup keyring (keys.go), before it is streamed: the maintenance
// agent, every other agent writing to the repository and anyone holding the
// repository password only ever see ciphertext. The keyring is an encrypted
// setting; the recovery kit (server/internal/recoverykit) carries all of its
// keys, the repository password, the server key and the commands to restore
// with plain restic and age.
package selfbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/staleness"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// JobType is the Job.Type of a self-backup run.
const JobType = "server_backup"

// cronTag names the single gocron entry of the service.
const cronTag = "self-backup"

// AgentDispatcher is the part of agentmanager.Manager the service uses.
type AgentDispatcher interface {
	IsConnected(agentID string) bool
	Dispatch(agentID string, job *proto.JobAssignment) error
}

// Queue is the part of destqueue.Dispatcher the service uses.
type Queue interface {
	AdmitNew(jobID uuid.UUID, jobType string) destqueue.AdmitFunc
	Enqueue(ctx context.Context, jobID uuid.UUID) error
}

// destinationPayload mirrors the struct of the same name in
// agent/internal/executor: the resolved destination of the job.
type destinationPayload struct {
	DestinationID string            `json:"destination_id"`
	Type          string            `json:"type"`
	RepoURL       string            `json:"repo_url"`
	Credentials   string            `json:"credentials"`
	Config        string            `json:"config"`
	Env           map[string]string `json:"env"`
	RepoMustExist bool              `json:"repo_must_exist"`
}

// jobPayload is the JSON payload of a JOB_TYPE_SERVER_BACKUP job. It must match
// serverBackupPayload in agent/internal/executor field for field.
type jobPayload struct {
	Destination  destinationPayload `json:"destination"`
	RepoPassword string             `json:"repo_password"`
	Tag          string             `json:"tag"`
	// KeyTag is added to the snapshot next to Tag: KeyTagPrefix and the
	// fingerprint of the archive key the archive is encrypted to.
	KeyTag   string `json:"key_tag"`
	Filename string `json:"filename"`
	KeepLast int    `json:"keep_last"`
	// SkipForget leaves the older self-backups alone: set for an append-only
	// destination, where restic forget cannot run.
	SkipForget bool `json:"skip_forget"`
}

// Status is what the settings page and the dashboard show.
type Status struct {
	Settings
	Outcome
	// Supported is false when the database cannot be dumped (PostgreSQL
	// without pg_dump); Reason says why.
	Supported bool   `json:"supported"`
	Reason    string `json:"unsupported_reason,omitempty"`
	Driver    string `json:"driver"`
	// DestinationName is empty when no destination is set or it was deleted.
	DestinationName string `json:"destination_name"`
	// AgentName is the destination's maintenance agent, which runs the
	// self-backup. AgentProblem says why it cannot, empty when it can.
	AgentName    string     `json:"agent_name"`
	AgentProblem string     `json:"agent_problem"`
	NextRunAt    *time.Time `json:"next_run_at"`
	// Overdue is the dashboard's staleness rule applied to the self-backup:
	// no success for longer than StaleAfterHours, the automatic limit of its
	// schedule (staleness.Limit), as for a policy or a destination's
	// maintenance.
	Overdue         bool `json:"overdue"`
	StaleAfterHours int  `json:"stale_after_hours"`
	// Failing is Outcome.Failing: the last run failed, was cancelled or
	// was interrupted.
	Failing bool `json:"failing"`
	// ArchivePublicKey is the age recipient new archives are encrypted to,
	// empty before the first key exists; ArchiveKeys counts all the keys a
	// recovery kit carries, at most MaxArchiveKeys; Keys lists them.
	ArchivePublicKey string    `json:"archive_public_key"`
	ArchiveKeys      int       `json:"archive_keys"`
	MaxArchiveKeys   int       `json:"max_archive_keys"`
	Keys             []KeyInfo `json:"keys"`
}

// KeyInfo describes one archive key without its secret.
type KeyInfo struct {
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"public_key"`
	CreatedAt   time.Time `json:"created_at"`
	// Current is true for the key new archives are encrypted to.
	Current bool `json:"current"`
	// Tag marks the snapshots encrypted to this key.
	Tag string `json:"tag"`
}

// jobParams is what a self-backup job records in db.Job.Params: the
// fingerprint of the archive key chosen when the job was created. The
// archive streamed for the job is encrypted to that key, and the snapshot is
// tagged with it, even when the key is rotated while the job waits.
type jobParams struct {
	ArchiveKey string `json:"archive_key"`
}

// Service schedules and dispatches the self-backup. Create it with New.
type Service struct {
	cron     gocron.Scheduler
	settings repositories.SettingsRepository
	dests    repositories.DestinationRepository
	jobs     repositories.JobRepository
	agents   repositories.AgentRepository
	agentMgr AgentDispatcher
	queue    Queue
	src      Source
	logger   *zap.Logger
	now      func() time.Time
	lister   SnapshotLister
	running  atomic.Bool
	// reloadMu serialises Reload, so two saves cannot leave two cron entries.
	reloadMu sync.Mutex
}

// New creates the service. src describes the database and data directory the
// archive is made of. Call SetQueue, then Start.
func New(
	settings repositories.SettingsRepository,
	dests repositories.DestinationRepository,
	jobs repositories.JobRepository,
	agents repositories.AgentRepository,
	agentMgr AgentDispatcher,
	src Source,
	logger *zap.Logger,
) (*Service, error) {
	c, err := gocron.NewScheduler()
	if err != nil {
		return nil, fmt.Errorf("selfbackup: create scheduler: %w", err)
	}
	return &Service{
		cron:     c,
		settings: settings,
		dests:    dests,
		jobs:     jobs,
		agents:   agents,
		agentMgr: agentMgr,
		src:      src,
		logger:   logger.Named("self_backup"),
		now:      time.Now,
	}, nil
}

// SetQueue attaches the destination queue. Must be called before Start.
func (s *Service) SetQueue(q Queue) { s.queue = q }

// Start schedules the saved configuration and starts the scheduler.
func (s *Service) Start(ctx context.Context) error {
	n, err := SweepTemp(s.src)
	if err != nil {
		s.logger.Warn("self-backup: sweep leftover working directories", zap.Error(err))
	} else if n > 0 {
		s.logger.Info("self-backup: removed working directories left by an earlier run", zap.Int("count", n))
	}
	if err := s.Reload(ctx); err != nil {
		return err
	}
	s.cron.Start()
	s.running.Store(true)
	return nil
}

// Stop shuts the scheduler down, waiting for a tick in progress.
func (s *Service) Stop() error {
	if err := s.cron.Shutdown(); err != nil {
		return fmt.Errorf("selfbackup: scheduler shutdown: %w", err)
	}
	s.running.Store(false)
	return nil
}

// Reload replaces the cron entry with the saved settings. Called after the
// settings are saved.
func (s *Service) Reload(ctx context.Context) error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()

	s.cron.RemoveByTags(cronTag)
	cfg, _, err := LoadSettings(ctx, s.settings)
	if err != nil {
		return err
	}
	if !cfg.Enabled || cfg.Schedule == "" || cfg.DestinationID == nil {
		s.logger.Info("self-backup not scheduled", zap.Bool("enabled", cfg.Enabled))
		return nil
	}
	_, err = s.cron.NewJob(
		gocron.CronJob(cfg.Schedule, false),
		gocron.NewTask(s.tick),
		gocron.WithTags(cronTag),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	if err != nil {
		return fmt.Errorf("selfbackup: schedule %q: %w", cfg.Schedule, err)
	}
	s.logger.Info("self-backup scheduled", zap.String("schedule", cfg.Schedule))
	return nil
}

// tick runs one scheduled self-backup. A run that cannot even be dispatched
// (agent offline, destination gone) is recorded as a failed outcome, so the
// dashboard shows it instead of waiting for it to become overdue.
func (s *Service) tick() {
	ctx := context.Background()
	cfg, _, err := LoadSettings(ctx, s.settings)
	if err != nil {
		s.logger.Warn("self-backup tick: load settings", zap.Error(err))
		return
	}
	if !cfg.Enabled {
		return
	}
	if _, err := s.run(ctx, cfg, ""); err != nil {
		s.logger.Warn("self-backup tick did not dispatch", zap.Error(err))
		if err := saveOutcome(ctx, s.settings, uuid.Nil, "failed", err.Error(), s.now()); err != nil {
			s.logger.Warn("self-backup: record the failed tick", zap.Error(err))
		}
	}
}

// TriggerNow starts a self-backup immediately, also when the schedule is
// disabled, as long as a destination is set. requestedBy is the admin's email.
func (s *Service) TriggerNow(ctx context.Context, requestedBy string) (*db.Job, error) {
	cfg, _, err := LoadSettings(ctx, s.settings)
	if err != nil {
		return nil, err
	}
	return s.run(ctx, cfg, requestedBy)
}

// ErrNotReady wraps every reason a self-backup cannot be dispatched now.
var ErrNotReady = errors.New("the self-backup cannot run")

// run checks that the self-backup can run, creates its job and starts it, or
// queues it when the destination is busy.
func (s *Service) run(ctx context.Context, cfg Settings, requestedBy string) (*db.Job, error) {
	if err := s.identityBound(); err != nil {
		return nil, err
	}
	if err := Supported(s.src.Driver); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotReady, err)
	}
	if cfg.DestinationID == nil {
		return nil, fmt.Errorf("%w: no destination is configured", ErrNotReady)
	}
	dest, err := s.dests.GetByID(ctx, *cfg.DestinationID)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil, fmt.Errorf("%w: the configured destination no longer exists", ErrNotReady)
	}
	if err != nil {
		return nil, err
	}
	agentID, password, err := s.readiness(ctx, dest)
	if err != nil {
		return nil, err
	}
	active, err := s.jobs.HasActiveJobOfType(ctx, JobType, dest.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, fmt.Errorf("%w: a self-backup is already queued or running", ErrNotReady)
	}
	keys, err := s.EnsureKey(ctx)
	if err != nil {
		return nil, err
	}
	fp := keys[len(keys)-1].Fingerprint()
	if err := recordKeyUse(ctx, s.settings, fp, dest.ID); err != nil {
		return nil, err
	}
	params, err := json.Marshal(jobParams{ArchiveKey: fp})
	if err != nil {
		return nil, err
	}

	job := &db.Job{AgentID: agentID, Type: JobType, Status: "pending", RequestedBy: requestedBy, Params: string(params)}
	if err := s.jobs.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("selfbackup: create job: %w", err)
	}
	if err := s.jobs.CreateDestination(ctx, &db.JobDestination{JobID: job.ID, DestinationID: dest.ID, Status: "pending"}); err != nil {
		s.logger.Error("selfbackup: create job destination", zap.String("job_id", job.ID.String()), zap.Error(err))
	}

	err = s.start(ctx, job, dest, cfg, password, s.queue.AdmitNew(job.ID, job.Type))
	if errors.Is(err, destqueue.ErrNotAdmitted) {
		return job, s.queue.Enqueue(ctx, job.ID)
	}
	return job, err
}

// errIdentityUnbound is why the self-backup refuses to run without auto-PKI.
var errIdentityUnbound = fmt.Errorf("%w: agents are not authenticated by their certificate (the server does not use its own PKI), so any holder of the agent secret could fetch the archive in the maintenance agent's name", ErrNotReady)

func (s *Service) identityBound() error {
	if !s.src.AgentIdentityBound {
		return errIdentityUnbound
	}
	return nil
}

// EnsureKey creates the archive encryption key if there is none yet. It is
// called when the self-backup is enabled, so a recovery kit exported from
// then on already holds the key, and before each run.
func (s *Service) EnsureKey(ctx context.Context) (Keyring, error) {
	return EnsureKey(ctx, s.settings, s.now())
}

// RotateKey adds a new archive encryption key, used from the next run on.
func (s *Service) RotateKey(ctx context.Context) (Keyring, error) {
	return RotateKey(ctx, s.settings, s.now())
}

// readiness returns the agent that runs the self-backup of dest and the
// repository password, or why the self-backup cannot run there.
func (s *Service) readiness(ctx context.Context, dest *db.Destination) (uuid.UUID, string, error) {
	if dest.RetentionAgentID == nil {
		return uuid.Nil, "", fmt.Errorf("%w: the destination has no maintenance agent: choose one on the destination page", ErrNotReady)
	}
	agent, err := s.agents.GetByID(ctx, *dest.RetentionAgentID)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("%w: the maintenance agent of the destination was not found", ErrNotReady)
	}
	if !agent.ServerBackupAvailable {
		return uuid.Nil, "", fmt.Errorf("%w: the maintenance agent %q is too old to run the self-backup: update it", ErrNotReady, agent.Name)
	}
	policies, err := s.dests.ListPoliciesByDestination(ctx, dest.ID)
	if err != nil {
		return uuid.Nil, "", err
	}
	password := destutil.RepoPassword(dest, policies)
	if password == "" {
		return uuid.Nil, "", fmt.Errorf("%w: the repository password of the destination is unknown: attach a policy or import the repository first", ErrNotReady)
	}
	if !s.agentMgr.IsConnected(agent.ID.String()) {
		return uuid.Nil, "", fmt.Errorf("%w: the maintenance agent %q is offline", ErrNotReady, agent.Name)
	}
	return agent.ID, password, nil
}

// StartQueued implements destqueue.Starter for self-backups that waited for
// their destination.
func (s *Service) StartQueued(ctx context.Context, job *db.Job, admit destqueue.AdmitFunc) error {
	destIDs, err := s.jobs.ListQueuedDestinationIDs(ctx, job.ID)
	if err != nil {
		return err
	}
	if len(destIDs) != 1 {
		return s.failQueued(ctx, job.ID, "the self-backup has no destination left to run against")
	}
	dest, err := s.dests.GetByID(ctx, destIDs[0])
	if errors.Is(err, repositories.ErrNotFound) {
		return s.failQueued(ctx, job.ID, "the destination was deleted while the self-backup was waiting")
	}
	if err != nil {
		return err
	}
	cfg, _, err := LoadSettings(ctx, s.settings)
	if err != nil {
		return err
	}
	if cfg.DestinationID == nil || *cfg.DestinationID != dest.ID {
		return s.failQueued(ctx, job.ID, "the self-backup destination changed while this run was waiting")
	}
	if dest.RetentionAgentID == nil || *dest.RetentionAgentID != job.AgentID {
		return s.failQueued(ctx, job.ID, "the destination's maintenance agent changed while the self-backup was waiting")
	}
	_, password, err := s.readiness(ctx, dest)
	if err != nil {
		return s.failQueued(ctx, job.ID, err.Error())
	}
	return s.start(ctx, job, dest, cfg, password, admit)
}

func (s *Service) failQueued(ctx context.Context, jobID uuid.UUID, msg string) error {
	now := s.now().UTC()
	if err := saveOutcome(ctx, s.settings, jobID, "failed", msg, now); err != nil {
		s.logger.Warn("self-backup: record the failed run", zap.Error(err))
	}
	return s.jobs.UpdateStatus(ctx, jobID, "failed", nil, &now, msg)
}

// start claims the destination through admit and dispatches the job.
func (s *Service) start(ctx context.Context, job *db.Job, dest *db.Destination, cfg Settings, password string, admit destqueue.AdmitFunc) error {
	admitted, err := admit(ctx, []uuid.UUID{dest.ID})
	if err != nil {
		return fmt.Errorf("selfbackup: acquire destination: %w", err)
	}
	if !admitted {
		return destqueue.ErrNotAdmitted
	}
	if err := s.dispatch(job, dest, cfg, password); err != nil {
		if relErr := s.dests.ReleaseBusy(ctx, dest.ID, job.ID); relErr != nil {
			s.logger.Error("selfbackup: release destination after dispatch failure", zap.Error(relErr))
		}
		return err
	}
	return nil
}

func (s *Service) dispatch(job *db.Job, dest *db.Destination, cfg Settings, password string) error {
	fp, err := archiveKeyOf(job)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(jobPayload{
		Destination: destinationPayload{
			DestinationID: dest.ID.String(),
			Type:          dest.Type,
			RepoURL:       destutil.BuildRepoURL(dest),
			Credentials:   string(dest.Credentials),
			Config:        dest.Config,
			Env:           destutil.BuildEnv(dest),
			RepoMustExist: dest.RepoInitializedAt != nil,
		},
		RepoPassword: password,
		Tag:          SnapshotTag,
		KeyTag:       KeyTagPrefix + fp,
		Filename:     ArchiveFilename,
		KeepLast:     cfg.KeepLast,
		SkipForget:   dest.AppendOnly,
	})
	if err != nil {
		return fmt.Errorf("selfbackup: encode payload: %w", err)
	}
	if err := s.agentMgr.Dispatch(job.AgentID.String(), &proto.JobAssignment{
		JobId:   job.ID.String(),
		Type:    proto.JobType_JOB_TYPE_SERVER_BACKUP,
		Payload: payload,
	}); err != nil {
		return fmt.Errorf("selfbackup: dispatch: %w", err)
	}
	s.logger.Info("self-backup dispatched",
		zap.String("job_id", job.ID.String()),
		zap.String("destination_id", dest.ID.String()),
		zap.String("agent_id", job.AgentID.String()),
	)
	return nil
}

// archiveKeyOf returns the archive key fingerprint a job was created with.
func archiveKeyOf(job *db.Job) (string, error) {
	var p jobParams
	if job.Params != "" {
		if err := json.Unmarshal([]byte(job.Params), &p); err != nil {
			return "", fmt.Errorf("selfbackup: unreadable job parameters: %w", err)
		}
	}
	if p.ArchiveKey == "" {
		return "", errors.New("selfbackup: the job records no archive key")
	}
	return p.ArchiveKey, nil
}

// WriteArchive streams the archive of the self-backup job jobID to w,
// encrypted to the archive key the job was created with. Called by the gRPC
// server for the agent running that job.
func (s *Service) WriteArchive(ctx context.Context, jobID uuid.UUID, w io.Writer) error {
	if err := s.identityBound(); err != nil {
		return err
	}
	job, err := s.jobs.GetByID(ctx, jobID)
	if err != nil {
		return fmt.Errorf("selfbackup: load job: %w", err)
	}
	fp, err := archiveKeyOf(job)
	if err != nil {
		return err
	}
	keys, err := LoadKeyring(ctx, s.settings)
	if err != nil {
		return err
	}
	key, ok := keys.Find(fp)
	if !ok {
		return fmt.Errorf("selfbackup: the archive key %s of this job was retired: run the self-backup again", fp)
	}
	src := s.src
	src.Recipient = key.Identity.Recipient()
	return WriteArchive(ctx, w, src)
}

// StreamTimeout is how long one archive stream may last (Settings).
func (s *Service) StreamTimeout(ctx context.Context) time.Duration {
	cfg, _, err := LoadSettings(ctx, s.settings)
	if err != nil {
		return DefaultStreamTimeoutMinutes * time.Minute
	}
	return cfg.StreamTimeout()
}

// RecordOutcome stores the terminal status of a self-backup job. Jobs of any
// other type are ignored. Called by the gRPC server when a job ends.
func (s *Service) RecordOutcome(ctx context.Context, jobID uuid.UUID, status, errMsg string, at time.Time) {
	job, err := s.jobs.GetByID(ctx, jobID)
	if err != nil || job.Type != JobType {
		return
	}
	// The agent's final message is a success note, not an error.
	if status == "succeeded" {
		errMsg = ""
	}
	if err := saveOutcome(ctx, s.settings, jobID, status, errMsg, at); err != nil {
		s.logger.Warn("self-backup: record outcome", zap.String("job_id", jobID.String()), zap.Error(err))
	}
}

// catchUpOutcome records the newest self-backup job when it ended after the
// recorded outcome without reaching RecordOutcome: a job marked interrupted
// when its agent disconnected or the server restarted is never reported by
// an agent. It returns the outcome to show.
func (s *Service) catchUpOutcome(ctx context.Context, out Outcome) Outcome {
	jobs, _, err := s.jobs.ListFiltered(ctx, repositories.JobFilter{Type: JobType}, repositories.ListOptions{Limit: 1})
	if err != nil || len(jobs) == 0 {
		return out
	}
	j := jobs[0]
	if j.ID.String() == out.LastJobID {
		return out
	}
	switch j.Status {
	case "succeeded", "failed", "cancelled", "interrupted":
	default:
		return out
	}
	at := j.CreatedAt
	if j.EndedAt != nil {
		at = *j.EndedAt
	}
	if out.LastRunAt != nil && !at.After(*out.LastRunAt) {
		return out
	}
	errMsg := j.Error
	if j.Status == "succeeded" {
		errMsg = ""
	}
	if err := saveOutcome(ctx, s.settings, j.ID, j.Status, errMsg, at); err != nil {
		s.logger.Warn("self-backup: record the outcome of a job that ended unreported", zap.String("job_id", j.ID.String()), zap.Error(err))
		return out
	}
	if _, latest, err := LoadSettings(ctx, s.settings); err == nil {
		return latest
	}
	return out
}

// Status reports the configuration, the last outcome, the next run and
// whether the self-backup is overdue.
func (s *Service) Status(ctx context.Context) (Status, error) {
	cfg, out, err := LoadSettings(ctx, s.settings)
	if err != nil {
		return Status{}, err
	}
	out = s.catchUpOutcome(ctx, out)
	now := s.now().UTC()
	st := Status{Settings: cfg, Outcome: out, Supported: true, Driver: s.src.Driver, Failing: out.Failing()}
	if st.Driver == "" {
		st.Driver = DriverSQLite
	}
	if err := Supported(s.src.Driver); err != nil {
		st.Supported, st.Reason = false, err.Error()
	}
	if err := s.identityBound(); err != nil {
		st.Supported, st.Reason = false, err.Error()
	}
	if cfg.DestinationID != nil {
		if dest, err := s.dests.GetByID(ctx, *cfg.DestinationID); err == nil {
			st.DestinationName = dest.Name
			if dest.RetentionAgentID != nil {
				if agent, err := s.agents.GetByID(ctx, *dest.RetentionAgentID); err == nil {
					st.AgentName = agent.Name
				}
			}
			if _, _, err := s.readiness(ctx, dest); err != nil {
				st.AgentProblem = err.Error()
			}
		} else {
			st.AgentProblem = fmt.Sprintf("%v: the configured destination no longer exists", ErrNotReady)
		}
	}
	keys, err := LoadKeyring(ctx, s.settings)
	if err != nil {
		return Status{}, err
	}
	if id := keys.Current(); id != nil {
		st.ArchivePublicKey = id.Recipient().String()
	}
	st.ArchiveKeys = len(keys)
	st.MaxArchiveKeys = MaxKeys
	st.Keys = make([]KeyInfo, 0, len(keys))
	for i, k := range keys {
		st.Keys = append(st.Keys, KeyInfo{
			Fingerprint: k.Fingerprint(),
			PublicKey:   k.Identity.Recipient().String(),
			CreatedAt:   k.CreatedAt,
			Current:     i == len(keys)-1,
			Tag:         KeyTagPrefix + k.Fingerprint(),
		})
	}
	if cfg.Enabled {
		st.NextRunAt = cfg.NextRun(now)
		limit := staleness.Limit(db.StaleAuto, cfg.Schedule, time.Local, now)
		st.Overdue = overdue(cfg, out, limit, now)
		st.StaleAfterHours = int(limit / time.Hour)
	}
	return st, nil
}

// overdue reports whether the self-backup has gone longer than limit without
// a success, counted from the last success or, when the configuration changed
// since (or before any success), from that change. A limit of 0 (a schedule
// that never fires) is never overdue.
func overdue(cfg Settings, out Outcome, limit time.Duration, now time.Time) bool {
	base := out.LastSuccessAt
	if base == nil || (cfg.ConfiguredAt != nil && cfg.ConfiguredAt.After(*base)) {
		base = cfg.ConfiguredAt
	}
	if base == nil || limit <= 0 {
		return false
	}
	return now.Sub(*base) > limit
}
