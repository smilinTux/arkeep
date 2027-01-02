// Package restoretestscheduler runs the automatic restore tests of each policy
// on their own schedule (ADR 0033, issue #503). A green backup says that the
// data was written, not that it can be restored: a restore test has the agent
// restore a sample of the latest snapshots into a scratch folder and check it.
//
// It mirrors server/internal/checkscheduler, with one gocron entry per policy.
// Every tick starts one job (type db.JobTypeRestoreTest) per enabled
// destination of the policy: each destination is a repository of its own, and
// one can be broken while another works. A job runs on the policy's agent, with
// the credentials its backups use, as a restore would.
//
// Dispatch flow, for each destination:
//  1. Tick fires (or TriggerNow)
//  2. If the test cannot run (the agent is offline or too old, there is no
//     snapshot yet, one is already queued), log and skip: nothing is
//     persisted, the next scheduled tick will try again
//  3. Create a Job + one JobDestination
//  4. Claim the destination, shared like a backup, since the test only reads
//     the repository. While a retention sweep, a check or a repair holds it,
//     the job waits in status "waiting" and package destqueue starts it
//  5. Resolve the latest snapshots and dispatch a JOB_TYPE_RESTORE_TEST
//     JobAssignment to the agent
//
// The outcome is recorded on the policy's destination (LastRestoreTest*) by
// the gRPC server when the agent reports the job's terminal status.
package restoretestscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destqueue"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/healthcheck"
	"github.com/arkeep-io/arkeep/server/internal/policyutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// DefaultSchedule is used when restore tests are turned on without a
// schedule: every Sunday at 05:00.
const DefaultSchedule = "0 5 * * 0"

// Bounds of a policy's size limit.
const (
	MinMaxBytes int64 = 1 << 20 // 1 MiB
	MaxMaxBytes int64 = 1 << 40 // 1 TiB
)

var (
	// ErrOff is returned by TriggerNow for a policy whose restore tests are off.
	ErrOff = errors.New("restore tests are off for this policy")
	// errAlreadyActive skips a test while the same one is already pending,
	// queued or running: that one does the work.
	errAlreadyActive = errors.New("a restore test of this destination is already queued or running")
	// errNoSnapshot skips a test while there is nothing to test yet.
	errNoSnapshot = errors.New("the policy has no snapshot on this destination yet")
)

// Params are the settings a restore test Job runs with, stored as JSON in
// db.Job.Params when the Job is created. RepoEpoch is the destination's at
// that moment, so the outcome is not recorded for a repository that has been
// replaced since.
type Params struct {
	Mode      string `json:"mode"`
	MaxBytes  int64  `json:"max_bytes"`
	RepoEpoch int    `json:"repo_epoch,omitempty"`
}

// ParseParams decodes the Params of a restore test Job.
func ParseParams(raw string) (Params, error) {
	var p Params
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return Params{}, fmt.Errorf("invalid restore test settings: %w", err)
	}
	return p, restoretest.ValidateRun(p.Mode, p.MaxBytes)
}

// destinationPayload mirrors the struct of the same name in
// server/internal/scheduler and agent/internal/executor.
type destinationPayload struct {
	DestinationID string            `json:"destination_id"`
	Type          string            `json:"type"`
	RepoURL       string            `json:"repo_url"`
	Credentials   string            `json:"credentials"`
	Config        string            `json:"config"`
	Env           map[string]string `json:"env"`
}

// restoreTestPayload is the JSON payload of a JOB_TYPE_RESTORE_TEST job. It
// must match agent/internal/executor's identical type field for field.
type restoreTestPayload struct {
	Destination  destinationPayload    `json:"destination"`
	RepoPassword string                `json:"repo_password"`
	Mode         string                `json:"mode"`
	MaxBytes     int64                 `json:"max_bytes"`
	Snapshots    []restoreTestSnapshot `json:"snapshots"`
}

type restoreTestSnapshot struct {
	ResticSnapshotID string `json:"restic_snapshot_id"`
	CommandSource    string `json:"command_source,omitempty"`
}

// RestoreTestScheduler creates and dispatches restore test jobs, one gocron
// entry per policy. The zero value is not usable: create one with New.
type RestoreTestScheduler struct {
	cron      gocron.Scheduler
	policies  repositories.PolicyRepository
	dests     repositories.DestinationRepository
	snapshots repositories.SnapshotRepository
	jobs      repositories.JobRepository
	agents    repositories.AgentRepository
	agentMgr  *agentmanager.Manager
	logger    *zap.Logger
	running   atomic.Bool
	// queue holds the tests whose destination is busy. Required before the
	// first test; set via SetQueue.
	queue *destqueue.Dispatcher
	// pinger may be nil. Set via SetPinger; used to ping the policy's restore
	// test check when a scheduled test is skipped.
	pinger *healthcheck.Pinger
}

// SetPinger attaches the Healthchecks pinger. Safe to skip.
func (s *RestoreTestScheduler) SetPinger(p *healthcheck.Pinger) {
	s.pinger = p
}

// SetQueue attaches the destination queue. Must be called before Start.
func (s *RestoreTestScheduler) SetQueue(q *destqueue.Dispatcher) {
	s.queue = q
}

// New constructs a RestoreTestScheduler. Call Start once the database
// connection is established.
func New(
	policies repositories.PolicyRepository,
	dests repositories.DestinationRepository,
	snapshots repositories.SnapshotRepository,
	jobs repositories.JobRepository,
	agents repositories.AgentRepository,
	agentMgr *agentmanager.Manager,
	logger *zap.Logger,
) (*RestoreTestScheduler, error) {
	c, err := gocron.NewScheduler()
	if err != nil {
		return nil, fmt.Errorf("failed to create gocron scheduler: %w", err)
	}
	return &RestoreTestScheduler{
		cron:      c,
		policies:  policies,
		dests:     dests,
		snapshots: snapshots,
		jobs:      jobs,
		agents:    agents,
		agentMgr:  agentMgr,
		logger:    logger.Named("restore_test_scheduler"),
	}, nil
}

// Start schedules every policy with restore tests on and starts the
// underlying gocron scheduler.
func (s *RestoreTestScheduler) Start(ctx context.Context) error {
	policies, err := s.policies.ListWithRestoreTests(ctx)
	if err != nil {
		return fmt.Errorf("failed to load policies with restore tests: %w", err)
	}
	for i := range policies {
		if err := s.addJob(&policies[i]); err != nil {
			s.logger.Error("failed to schedule the restore tests of a policy",
				zap.String("policy_id", policies[i].ID.String()),
				zap.String("policy_name", policies[i].Name),
				zap.Error(err),
			)
		}
	}
	s.logger.Info("restore test scheduler started", zap.Int("policies_scheduled", len(policies)))
	s.cron.Start()
	s.running.Store(true)
	return nil
}

// Stop shuts down the underlying gocron scheduler, waiting for any running
// job function to complete before returning.
func (s *RestoreTestScheduler) Stop() error {
	if err := s.cron.Shutdown(); err != nil {
		return fmt.Errorf("restore test scheduler shutdown error: %w", err)
	}
	s.running.Store(false)
	s.logger.Info("restore test scheduler stopped")
	return nil
}

// IsRunning reports whether the scheduler has been started and not yet stopped.
func (s *RestoreTestScheduler) IsRunning() bool {
	return s.running.Load()
}

// Scheduled reports whether the policy's restore tests run on a schedule: they
// are on, and the policy is not paused.
func Scheduled(p *db.Policy) bool {
	return p.Enabled && p.RestoreTestMode != restoretest.ModeOff && p.RestoreTestSchedule != ""
}

func (s *RestoreTestScheduler) addJob(p *db.Policy) error {
	if !Scheduled(p) {
		return nil
	}
	policyID := p.ID
	_, err := s.cron.NewJob(
		gocron.CronJob(p.RestoreTestSchedule, false),
		gocron.NewTask(func() { s.tick(context.Background(), policyID) }),
		gocron.WithTags(policyID.String()),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	return err
}

// UpdatePolicy makes the schedule match a policy that was created or changed.
// Safe to call while the scheduler is running.
func (s *RestoreTestScheduler) UpdatePolicy(p *db.Policy) error {
	s.cron.RemoveByTags(p.ID.String())
	if err := s.addJob(p); err != nil {
		return fmt.Errorf("failed to schedule the restore tests of policy %s: %w", p.ID, err)
	}
	return nil
}

// RemovePolicy removes a deleted policy from the scheduler.
func (s *RestoreTestScheduler) RemovePolicy(policyID uuid.UUID) {
	s.cron.RemoveByTags(policyID.String())
}

// Result is what became of the test of one destination: a Job, or the reason
// (Err) why none was started.
type Result struct {
	DestinationID   uuid.UUID
	DestinationName string
	Job             *db.Job
	Err             error
}

// tick is a scheduled run: it tests every destination of the policy, unless
// the policy no longer qualifies.
func (s *RestoreTestScheduler) tick(ctx context.Context, policyID uuid.UUID) {
	p, destinations, err := s.policies.GetByIDWithDestinations(ctx, policyID)
	if err != nil {
		s.logger.Warn("failed to reload policy for its restore tests",
			zap.String("policy_id", policyID.String()),
			zap.Error(err),
		)
		return
	}
	if !Scheduled(p) {
		return
	}
	for _, r := range s.run(ctx, p, destinations) {
		// A test already in flight does the work, and before the first backup
		// there is nothing to test: neither is a failure.
		if r.Err == nil || errors.Is(r.Err, errAlreadyActive) || errors.Is(r.Err, errNoSnapshot) {
			continue
		}
		s.pinger.ReportRestoreTestSkipped(ctx, p, r.DestinationName, r.Err.Error())
	}
}

// TriggerNow tests every enabled destination of a policy at once, bypassing
// the schedule. A busy destination is not an error: its test is queued.
// Returns ErrOff when the policy's restore tests are off.
func (s *RestoreTestScheduler) TriggerNow(ctx context.Context, policyID uuid.UUID) ([]Result, error) {
	p, destinations, err := s.policies.GetByIDWithDestinations(ctx, policyID)
	if err != nil {
		return nil, fmt.Errorf("policy not found: %w", err)
	}
	if p.RestoreTestMode == restoretest.ModeOff {
		return nil, ErrOff
	}
	return s.run(ctx, p, destinations), nil
}

// run starts the test of every enabled destination.
func (s *RestoreTestScheduler) run(ctx context.Context, p *db.Policy, destinations []repositories.PolicyDestinationWithName) []Result {
	var results []Result
	for i := range destinations {
		pd := &destinations[i]
		if !pd.DestinationEnabled {
			continue
		}
		r := Result{DestinationID: pd.DestinationID, DestinationName: pd.DestinationName}
		r.Job, r.Err = s.runJob(ctx, p, pd.DestinationID)
		if r.Err != nil {
			s.logger.Warn("restore test not started",
				zap.String("policy_id", p.ID.String()),
				zap.String("destination_id", pd.DestinationID.String()),
				zap.Error(r.Err),
			)
		}
		results = append(results, r)
	}
	return results
}

// runJob checks that the test can run, then creates its Job and JobDestination
// and starts it, or queues it when the destination is busy. Nothing is
// persisted when it cannot run.
func (s *RestoreTestScheduler) runJob(ctx context.Context, p *db.Policy, destinationID uuid.UUID) (*db.Job, error) {
	dest, err := s.dests.GetByID(ctx, destinationID)
	if err != nil {
		return nil, fmt.Errorf("failed to load the destination: %w", err)
	}
	if err := s.checkAgent(ctx, p.AgentID); err != nil {
		return nil, err
	}
	active, err := s.jobs.HasActivePolicyJobOfType(ctx, db.JobTypeRestoreTest, p.ID, dest.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, errAlreadyActive
	}
	if _, err := s.latestSnapshots(ctx, p, dest.ID); err != nil {
		return nil, err
	}

	params, err := json.Marshal(Params{Mode: p.RestoreTestMode, MaxBytes: p.RestoreTestMaxBytes, RepoEpoch: dest.RepoEpoch})
	if err != nil {
		return nil, fmt.Errorf("failed to encode restore test settings: %w", err)
	}
	job := &db.Job{
		PolicyID: &p.ID,
		AgentID:  p.AgentID,
		Type:     db.JobTypeRestoreTest,
		Status:   "pending",
		Params:   string(params),
	}
	if err := s.jobs.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("failed to create the restore test job: %w", err)
	}
	if err := s.jobs.CreateDestination(ctx, &db.JobDestination{
		JobID:         job.ID,
		DestinationID: dest.ID,
		Status:        "pending",
	}); err != nil {
		// Without this row the agent's result could not be recorded.
		return nil, errors.Join(
			fmt.Errorf("failed to create the destination of the restore test job: %w", err),
			s.fail(ctx, job.ID, "the restore test could not be prepared"),
		)
	}

	err = s.start(ctx, job, p, dest, s.queue.AdmitNew(job.ID, job.Type))
	if errors.Is(err, destqueue.ErrNotAdmitted) {
		return job, s.queue.Enqueue(ctx, job.ID)
	}
	if err != nil {
		return nil, errors.Join(err, s.fail(ctx, job.ID, err.Error()))
	}
	return job, nil
}

// checkAgent reports why the agent cannot run a restore test now, or nil.
func (s *RestoreTestScheduler) checkAgent(ctx context.Context, agentID uuid.UUID) error {
	agent, err := s.agents.GetByID(ctx, agentID)
	if err != nil {
		return fmt.Errorf("failed to load the policy's agent: %w", err)
	}
	if !agent.RestoreTestAvailable {
		return fmt.Errorf("agent %q does not support restore tests: update it", agent.Name)
	}
	if !s.agentMgr.IsConnected(agentID.String()) {
		return fmt.Errorf("agent %q is not connected", agent.Name)
	}
	return nil
}

// latestSnapshots returns the snapshots to test: the latest one of the
// policy's files, and of each of its command sources. A source the policy no
// longer has is left out: its old snapshots would be tested for ever.
func (s *RestoreTestScheduler) latestSnapshots(ctx context.Context, p *db.Policy, destinationID uuid.UUID) ([]restoreTestSnapshot, error) {
	paths, err := policyutil.SourcePaths(p.Sources)
	if err != nil {
		return nil, err
	}
	commands, err := policyutil.CommandSources(p.Sources)
	if err != nil {
		return nil, err
	}
	latest, err := s.snapshots.LatestBySource(ctx, p.ID, destinationID)
	if err != nil {
		return nil, err
	}
	var out []restoreTestSnapshot
	for _, snap := range latest {
		current := len(paths) > 0
		if snap.CommandSource != "" {
			current = slices.ContainsFunc(commands, func(c policyutil.CommandSource) bool { return c.Name == snap.CommandSource })
		}
		if current {
			out = append(out, restoreTestSnapshot{ResticSnapshotID: snap.SnapshotID, CommandSource: snap.CommandSource})
		}
	}
	if len(out) == 0 {
		return nil, errNoSnapshot
	}
	return out, nil
}

// StartQueued implements destqueue.Starter for restore tests. A test that no
// longer makes sense (the policy or the destination was deleted, or the
// policy moved to another agent) is closed as failed: the next scheduled tick
// creates a fresh one.
func (s *RestoreTestScheduler) StartQueued(ctx context.Context, job *db.Job, admit destqueue.AdmitFunc) error {
	destIDs, err := s.jobs.ListQueuedDestinationIDs(ctx, job.ID)
	if err != nil {
		return err
	}
	if len(destIDs) != 1 || job.PolicyID == nil {
		return s.fail(ctx, job.ID, "the restore test has no destination left to run against")
	}
	p, destinations, err := s.policies.GetByIDWithDestinations(ctx, *job.PolicyID)
	if errors.Is(err, repositories.ErrNotFound) {
		return s.fail(ctx, job.ID, "the policy was deleted while this restore test was waiting")
	}
	if err != nil {
		return fmt.Errorf("failed to load policy %s: %w", *job.PolicyID, err)
	}
	if !slices.ContainsFunc(destinations, func(pd repositories.PolicyDestinationWithName) bool { return pd.DestinationID == destIDs[0] }) {
		return s.fail(ctx, job.ID, "the policy no longer has this destination")
	}
	if p.AgentID != job.AgentID {
		return s.fail(ctx, job.ID, "the policy's agent changed while this restore test was waiting")
	}
	dest, err := s.dests.GetByID(ctx, destIDs[0])
	if err != nil {
		return fmt.Errorf("failed to load destination %s: %w", destIDs[0], err)
	}
	err = s.start(ctx, job, p, dest, admit)
	if errors.Is(err, errNoSnapshot) {
		return s.fail(ctx, job.ID, "the snapshots were removed while this restore test was waiting")
	}
	return err
}

func (s *RestoreTestScheduler) fail(ctx context.Context, jobID uuid.UUID, errMsg string) error {
	now := time.Now().UTC()
	return s.jobs.UpdateStatus(ctx, jobID, "failed", nil, &now, errMsg)
}

// start claims the destination through admit, then dispatches the test. When
// admit refuses, nothing is sent and destqueue.ErrNotAdmitted is returned.
func (s *RestoreTestScheduler) start(ctx context.Context, job *db.Job, p *db.Policy, dest *db.Destination, admit destqueue.AdmitFunc) error {
	admitted, err := admit(ctx, []uuid.UUID{dest.ID})
	if err != nil {
		return fmt.Errorf("failed to claim the destination: %w", err)
	}
	if !admitted {
		return destqueue.ErrNotAdmitted
	}
	if err := s.dispatch(ctx, job, p, dest); err != nil {
		if relErr := s.dests.ReleaseBusy(ctx, dest.ID, job.ID); relErr != nil {
			s.logger.Error("failed to release the destination after a dispatch failure",
				zap.String("destination_id", dest.ID.String()),
				zap.Error(relErr),
			)
		}
		return fmt.Errorf("failed to dispatch the restore test: %w", err)
	}
	return nil
}

func (s *RestoreTestScheduler) dispatch(ctx context.Context, job *db.Job, p *db.Policy, dest *db.Destination) error {
	params, err := ParseParams(job.Params)
	if err != nil {
		return err
	}
	// Resolved now that the destination is claimed: a retention sweep the test
	// waited for may have removed the snapshots seen when it was created.
	snapshots, err := s.latestSnapshots(ctx, p, dest.ID)
	if err != nil {
		return err
	}

	backupDest := destutil.ForRole(dest, destutil.RoleBackup)
	payload, err := json.Marshal(restoreTestPayload{
		Destination: destinationPayload{
			DestinationID: dest.ID.String(),
			Type:          dest.Type,
			RepoURL:       destutil.BuildRepoURL(backupDest),
			Credentials:   string(backupDest.Credentials),
			Config:        backupDest.Config,
			Env:           destutil.BuildEnv(backupDest),
		},
		RepoPassword: string(p.RepoPassword),
		Mode:         params.Mode,
		MaxBytes:     params.MaxBytes,
		Snapshots:    snapshots,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal the payload: %w", err)
	}
	if err := s.agentMgr.Dispatch(job.AgentID.String(), &proto.JobAssignment{
		JobId:    job.ID.String(),
		PolicyId: p.ID.String(),
		Type:     proto.JobType_JOB_TYPE_RESTORE_TEST,
		Payload:  payload,
	}); err != nil {
		return fmt.Errorf("agentmanager dispatch error: %w", err)
	}
	s.logger.Info("restore test dispatched",
		zap.String("job_id", job.ID.String()),
		zap.String("policy_id", p.ID.String()),
		zap.String("destination_id", dest.ID.String()),
		zap.String("agent_id", job.AgentID.String()),
		zap.Int("snapshots", len(snapshots)),
	)
	return nil
}
