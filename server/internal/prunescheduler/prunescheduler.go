// Package prunescheduler runs the prune of each Destination that has its
// own prune schedule (PruneSchedule). Such a destination's retention sweep
// only forgets (restic forget without --prune), which is cheap, so it can run
// often; the prune, which rewrites pack files and is what costs time and
// storage requests, runs here on its own, usually rarer, schedule with the
// destination's --max-unused. A destination without a prune schedule keeps
// pruning with every sweep, as before.
//
// It mirrors server/internal/checkscheduler: one gocron entry per
// Destination, run by the destination's maintenance agent (RetentionAgentID),
// skipped outright when that agent is offline, and serialized against
// backups, sweeps and checks by the destination's lock (exclusive, like any
// job other than a backup). Like retention, it never runs on an append-only
// destination or one with retention switched off.
//
// Dispatch flow:
//  1. Tick fires (or TriggerNow)
//  2. If the maintenance agent is not connected, log and skip: nothing is
//     persisted, the next scheduled tick will try again
//  3. Create a Job (type "prune", PolicyID nil) + one JobDestination
//  4. Acquire the destination's lock; if it is held, the job waits in status
//     "waiting" and package destqueue starts it once the destination is free
//  5. Dispatch a JOB_TYPE_FORGET JobAssignment whose payload has prune_only
//     set: the agent runs restic prune alone
//
// The outcome is recorded on the destination (LastPrune*) by the gRPC server
// when the agent reports the job's terminal status.
package prunescheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/retentionscheduler"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// JobType is the db.Job.Type of a prune job.
const JobType = "prune"

// destinationPayload mirrors the struct of the same name in
// server/internal/retentionscheduler and agent/internal/executor.
type destinationPayload struct {
	DestinationID string            `json:"destination_id"`
	Type          string            `json:"type"`
	RepoURL       string            `json:"repo_url"`
	Credentials   string            `json:"credentials"`
	Config        string            `json:"config"`
	Env           map[string]string `json:"env"`
}

// prunePayload is the JSON payload of a prune job: a JOB_TYPE_FORGET payload
// (agent/internal/executor's retentionSweepPayload) without keep rules or
// tags, with prune_only set.
type prunePayload struct {
	Destination  destinationPayload `json:"destination"`
	RepoPassword string             `json:"repo_password"`
	Tags         []string           `json:"tags"`
	Prune        retention.Prune    `json:"prune"`
	PruneOnly    bool               `json:"prune_only"`
}

// PruneScheduler wraps gocron and coordinates prune job creation and
// dispatch, one gocron entry per Destination. The zero value is not usable:
// create instances with New.
type PruneScheduler struct {
	cron     gocron.Scheduler
	dests    repositories.DestinationRepository
	jobs     repositories.JobRepository
	agents   repositories.AgentRepository
	agentMgr *agentmanager.Manager
	logger   *zap.Logger
	running  atomic.Bool
	// queue holds prunes whose destination is busy. Required before the
	// first prune; set via SetQueue.
	queue *destqueue.Dispatcher
}

// SetQueue attaches the destination queue. Must be called before Start.
func (s *PruneScheduler) SetQueue(q *destqueue.Dispatcher) {
	s.queue = q
}

// New constructs a PruneScheduler. Call Start once the database connection
// is established.
func New(
	dests repositories.DestinationRepository,
	jobs repositories.JobRepository,
	agents repositories.AgentRepository,
	agentMgr *agentmanager.Manager,
	logger *zap.Logger,
) (*PruneScheduler, error) {
	c, err := gocron.NewScheduler()
	if err != nil {
		return nil, fmt.Errorf("failed to create gocron scheduler: %w", err)
	}
	return &PruneScheduler{
		cron:     c,
		dests:    dests,
		jobs:     jobs,
		agents:   agents,
		agentMgr: agentMgr,
		logger:   logger.Named("prune_scheduler"),
	}, nil
}

// Start schedules every destination with a prune schedule and starts the
// underlying gocron scheduler. Destinations that could have one are those
// the retention scheduler loads, so no query of its own is needed.
func (s *PruneScheduler) Start(ctx context.Context) error {
	destinations, err := s.dests.ListWithRetentionSchedule(ctx)
	if err != nil {
		return fmt.Errorf("failed to load destinations with retention schedule: %w", err)
	}
	scheduled := 0
	for i := range destinations {
		if !eligible(&destinations[i]) {
			continue
		}
		if err := s.addJob(&destinations[i]); err != nil {
			s.logger.Error("failed to schedule destination prune",
				zap.String("destination_id", destinations[i].ID.String()),
				zap.String("destination_name", destinations[i].Name),
				zap.Error(err),
			)
			continue
		}
		scheduled++
	}
	s.logger.Info("prune scheduler started", zap.Int("destinations_scheduled", scheduled))
	s.cron.Start()
	s.running.Store(true)
	return nil
}

// Stop gracefully shuts down the underlying gocron scheduler, waiting for any
// currently running job functions to complete before returning.
func (s *PruneScheduler) Stop() error {
	if err := s.cron.Shutdown(); err != nil {
		return fmt.Errorf("prune scheduler shutdown error: %w", err)
	}
	s.running.Store(false)
	s.logger.Info("prune scheduler stopped")
	return nil
}

// IsRunning reports whether the scheduler has been started and not yet stopped.
func (s *PruneScheduler) IsRunning() bool {
	return s.running.Load()
}

// eligible reports whether a destination should have a gocron entry: it
// prunes on its own schedule, and retention may run there at all.
func eligible(dest *db.Destination) bool {
	return dest.Enabled && dest.RetentionEnabled && !dest.AppendOnly && dest.PruneSchedule != ""
}

func (s *PruneScheduler) addJob(dest *db.Destination) error {
	if !eligible(dest) {
		return nil
	}
	destID := dest.ID
	_, err := s.cron.NewJob(
		gocron.CronJob(dest.PruneSchedule, false),
		gocron.NewTask(func() {
			ctx := context.Background()
			d, err := s.dests.GetByID(ctx, destID)
			if err != nil {
				s.logger.Warn("failed to reload destination for prune tick",
					zap.String("destination_id", destID.String()),
					zap.Error(err),
				)
				return
			}
			if !eligible(d) {
				return
			}
			if _, err := s.runJob(ctx, d); err != nil {
				s.logger.Warn("prune tick did not dispatch",
					zap.String("destination_id", destID.String()),
					zap.Error(err),
				)
			}
		}),
		gocron.WithTags(destID.String()),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	return err
}

// AddDestination schedules a destination's prune. Safe to call while the
// scheduler is running. Called by the destinations API handler after a
// destination is created.
func (s *PruneScheduler) AddDestination(dest *db.Destination) error {
	if !eligible(dest) {
		return nil
	}
	if err := s.addJob(dest); err != nil {
		return fmt.Errorf("failed to add destination %s to prune scheduler: %w", dest.ID, err)
	}
	s.logger.Info("destination added to prune scheduler",
		zap.String("destination_id", dest.ID.String()),
		zap.String("destination_name", dest.Name),
		zap.String("schedule", dest.PruneSchedule),
	)
	return nil
}

// RemoveDestination removes a destination from the prune scheduler. Safe to
// call while the scheduler is running. Called on destination deletion.
func (s *PruneScheduler) RemoveDestination(destinationID uuid.UUID) error {
	s.cron.RemoveByTags(destinationID.String())
	return nil
}

// UpdateDestination reschedules a destination after its prune schedule,
// retention or enabled state has changed.
func (s *PruneScheduler) UpdateDestination(dest *db.Destination) error {
	s.cron.RemoveByTags(dest.ID.String())
	return s.AddDestination(dest)
}

// TriggerNow runs a destination's prune at once, bypassing its cron
// schedule. Returns the created Job, or an error if the prune could not be
// dispatched. A busy destination is not an error: the prune is queued and
// its Job returned.
func (s *PruneScheduler) TriggerNow(ctx context.Context, destinationID uuid.UUID) (*db.Job, error) {
	dest, err := s.dests.GetByID(ctx, destinationID)
	if err != nil {
		return nil, fmt.Errorf("destination not found: %w", err)
	}
	return s.runJob(ctx, dest)
}

// runJob checks the destination can be pruned, the repository password is
// known and the maintenance agent is connected and new enough, then creates
// the Job/JobDestination records and starts the prune, or queues it when the
// destination is busy. Returns an error (with nothing persisted) otherwise,
// or if a prune of this destination is already pending, queued or running.
func (s *PruneScheduler) runJob(ctx context.Context, dest *db.Destination) (*db.Job, error) {
	if dest.AppendOnly {
		return nil, fmt.Errorf("destination %s is append-only: prune cannot run", dest.ID)
	}
	if dest.PruneSchedule == "" {
		return nil, fmt.Errorf("destination %s prunes with every retention sweep", dest.ID)
	}
	if dest.RetentionAgentID == nil {
		return nil, fmt.Errorf("destination %s has no maintenance agent assigned", dest.ID)
	}
	agentID := *dest.RetentionAgentID

	password, err := s.repoPassword(ctx, dest)
	if err != nil {
		return nil, err
	}
	if err := retentionscheduler.CheckRetentionOptions(ctx, s.agents, dest, agentID); err != nil {
		return nil, fmt.Errorf("destination %s: %w", dest.ID, err)
	}
	if !s.agentMgr.IsConnected(agentID.String()) {
		return nil, fmt.Errorf("maintenance agent %s is not connected", agentID)
	}

	active, err := s.jobs.HasActiveJobOfType(ctx, JobType, dest.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, fmt.Errorf("a prune of destination %s is already queued or running", dest.ID)
	}

	job := &db.Job{
		AgentID: agentID,
		Type:    JobType,
		Status:  "pending",
	}
	if err := s.jobs.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("failed to create prune job record for destination %s: %w", dest.ID, err)
	}
	if err := s.jobs.CreateDestination(ctx, &db.JobDestination{
		JobID:         job.ID,
		DestinationID: dest.ID,
		Status:        "pending",
	}); err != nil {
		s.logger.Error("failed to create job destination record for prune job",
			zap.String("job_id", job.ID.String()),
			zap.String("destination_id", dest.ID.String()),
			zap.Error(err),
		)
	}

	err = s.start(ctx, job, dest, password, s.queue.AdmitNew(job.ID, job.Type))
	if errors.Is(err, destqueue.ErrNotAdmitted) {
		return job, s.queue.Enqueue(ctx, job.ID)
	}
	return job, err
}

// StartQueued implements destqueue.Starter for prunes. A prune whose
// destination was deleted, or whose settings no longer call for it, is
// closed as failed: the next scheduled tick creates a fresh one.
func (s *PruneScheduler) StartQueued(ctx context.Context, job *db.Job, admit destqueue.AdmitFunc) error {
	destIDs, err := s.jobs.ListQueuedDestinationIDs(ctx, job.ID)
	if err != nil {
		return err
	}
	if len(destIDs) != 1 {
		return s.failQueued(ctx, job.ID, "the prune has no destination left to run against")
	}
	dest, err := s.dests.GetByID(ctx, destIDs[0])
	if errors.Is(err, repositories.ErrNotFound) {
		return s.failQueued(ctx, job.ID, "the destination was deleted while this prune was waiting")
	}
	if err != nil {
		return fmt.Errorf("failed to load destination %s: %w", destIDs[0], err)
	}
	if dest.AppendOnly || dest.PruneSchedule == "" || dest.RetentionAgentID == nil || *dest.RetentionAgentID != job.AgentID {
		return s.failQueued(ctx, job.ID, "the destination's retention settings changed while this prune was waiting")
	}
	password, err := s.repoPassword(ctx, dest)
	if err != nil {
		return s.failQueued(ctx, job.ID, err.Error())
	}
	if err := retentionscheduler.CheckRetentionOptions(ctx, s.agents, dest, job.AgentID); err != nil {
		return s.failQueued(ctx, job.ID, err.Error())
	}
	return s.start(ctx, job, dest, password, admit)
}

// repoPassword resolves the password of the destination's repository.
func (s *PruneScheduler) repoPassword(ctx context.Context, dest *db.Destination) (string, error) {
	policies, err := s.dests.ListPoliciesByDestination(ctx, dest.ID)
	if err != nil {
		return "", fmt.Errorf("failed to load policies of destination %s: %w", dest.ID, err)
	}
	password := destutil.RepoPassword(dest, policies)
	if password == "" {
		return "", fmt.Errorf("the repository password of destination %s is unknown", dest.ID)
	}
	return password, nil
}

func (s *PruneScheduler) failQueued(ctx context.Context, jobID uuid.UUID, errMsg string) error {
	now := time.Now().UTC()
	return s.jobs.UpdateStatus(ctx, jobID, "failed", nil, &now, errMsg)
}

// start claims the destination's lock through admit, then dispatches the
// prune. When admit refuses, nothing is sent and destqueue.ErrNotAdmitted is
// returned.
func (s *PruneScheduler) start(ctx context.Context, job *db.Job, dest *db.Destination, password string, admit destqueue.AdmitFunc) error {
	admitted, err := admit(ctx, []uuid.UUID{dest.ID})
	if err != nil {
		return fmt.Errorf("failed to acquire destination busy gate: %w", err)
	}
	if !admitted {
		return destqueue.ErrNotAdmitted
	}
	if err := s.dispatch(job, dest, password); err != nil {
		if relErr := s.dests.ReleaseBusy(ctx, dest.ID, job.ID); relErr != nil {
			s.logger.Error("failed to release destination busy gate after dispatch failure",
				zap.String("destination_id", dest.ID.String()),
				zap.Error(relErr),
			)
		}
		return fmt.Errorf("failed to dispatch prune job: %w", err)
	}
	return nil
}

// newPayload builds the prune job payload of dest. A prune deletes data, so
// it gets the maintenance credentials when the destination has them, exactly
// like the retention sweep (ADR 0030).
func newPayload(dest *db.Destination, password string) prunePayload {
	maintDest := destutil.ForRole(dest, destutil.RoleMaintenance)
	return prunePayload{
		Destination: destinationPayload{
			DestinationID: maintDest.ID.String(),
			Type:          maintDest.Type,
			RepoURL:       destutil.BuildRepoURL(maintDest),
			Credentials:   string(maintDest.Credentials),
			Config:        maintDest.Config,
			Env:           destutil.BuildEnv(maintDest),
		},
		RepoPassword: password,
		Tags:         []string{},
		Prune:        destutil.RetentionPrune(dest),
		PruneOnly:    true,
	}
}

func (s *PruneScheduler) dispatch(job *db.Job, dest *db.Destination, password string) error {
	payloadBytes, err := json.Marshal(newPayload(dest, password))
	if err != nil {
		return fmt.Errorf("failed to marshal prune job payload: %w", err)
	}
	assignment := &proto.JobAssignment{
		JobId:   job.ID.String(),
		Type:    proto.JobType_JOB_TYPE_FORGET,
		Payload: payloadBytes,
	}
	if err := s.agentMgr.Dispatch(job.AgentID.String(), assignment); err != nil {
		return fmt.Errorf("agentmanager dispatch error: %w", err)
	}
	s.logger.Info("prune job dispatched",
		zap.String("job_id", job.ID.String()),
		zap.String("destination_id", dest.ID.String()),
		zap.String("agent_id", job.AgentID.String()),
		zap.String("max_unused", dest.PruneMaxUnused),
	)
	return nil
}
