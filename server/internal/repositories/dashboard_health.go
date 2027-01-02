package repositories

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// Fleet health: for every machine, whether its backups are in good shape,
// so the dashboard can say which one has no good backup and since when.

// HealthDays is the number of UTC days of backup outcomes a machine carries,
// today included, for its sparkline.
const HealthDays = 14

// Health values of a machine or a policy. They match the status vocabulary
// of the GUI (gui/src/lib/status.ts).
const (
	// HealthFailing: the latest finished backup saved no copy at all.
	HealthFailing = "failing"
	// HealthStale: no copy was saved within the staleness limit.
	HealthStale = "stale"
	// HealthWarning: the latest backup saved a copy, but not on every
	// destination (a partial success), or an unusual one waits for review.
	HealthWarning = "warning"
	// HealthRunning: a backup is queued or running and nothing is wrong.
	HealthRunning = "running"
	// HealthHealthy: the latest backup succeeded within the limit.
	HealthHealthy = "healthy"
	// HealthIdle: nothing to judge (disabled, or no run due yet).
	HealthIdle = "idle"
)

// healthRank orders health values worst first.
var healthRank = map[string]int{
	HealthFailing: 0,
	HealthStale:   1,
	HealthWarning: 2,
	HealthRunning: 3,
	HealthHealthy: 4,
	HealthIdle:    5,
}

const (
	// staleSampleRuns is how many consecutive runs of a schedule are looked
	// at to find its longest interval: enough to cover a weekday-only
	// schedule's weekend or a monthly one's longest month.
	staleSampleRuns = 16
	// staleMinimum is the shortest limit, so that a schedule that fires
	// every few minutes is not stale while one long backup runs.
	staleMinimum = 2 * time.Hour
)

// StaleLimit returns how long a policy on schedule may go without a good
// backup before it counts as stale: twice the longest interval between two
// consecutive runs from now on, rounded up to the hour and at least
// staleMinimum. One missed run is tolerated (a laptop off for a night, a
// backup that ran long), two are not. A schedule that cannot be parsed or
// never fires has no limit (0). location is where schedules without a
// CRON_TZ= prefix are evaluated, as in the scheduler.
func StaleLimit(schedule string, location *time.Location, now time.Time) time.Duration {
	sched, err := cron.ParseStandard(schedule)
	if err != nil {
		return 0
	}
	var longest time.Duration
	prev := sched.Next(now.In(location))
	for i := 0; i < staleSampleRuns && !prev.IsZero(); i++ {
		next := sched.Next(prev)
		if next.IsZero() {
			break
		}
		longest = max(longest, next.Sub(prev))
		prev = next
	}
	if longest == 0 {
		return 0
	}
	limit := (2 * longest).Truncate(time.Hour)
	if limit < 2*longest {
		limit += time.Hour
	}
	return max(limit, staleMinimum)
}

// policyStaleLimit is the staleness limit of a policy (or of a destination's
// retention or check) whose overdue alert setting is setting (db.StaleOff,
// db.StaleAuto or hours): the hours it was
// given, or else the limit derived from its schedule, which is also what
// db.StaleAuto means for the alerts. The dashboard judges a policy whose
// alert is off by its schedule too: off silences the alert, not the
// dashboard.
func policyStaleLimit(setting int, schedule string, location *time.Location, now time.Time) time.Duration {
	if setting > 0 {
		return time.Duration(setting) * time.Hour
	}
	return StaleLimit(schedule, location, now)
}

// FleetHealth is the health of every machine, worst first, and of every
// destination whose retention sweeps or integrity checks are watched.
type FleetHealth struct {
	Machines []MachineHealth
	// Destinations are the live destinations with retention or a check on
	// schedule, worst first.
	Destinations []DestinationHealth
}

// DestinationHealth is the health of a destination's maintenance: its
// retention sweeps and integrity checks. HealthStale when one of them has
// not succeeded within its limit, HealthHealthy when the watched ones have
// succeeded in time, HealthIdle when nothing has run yet.
type DestinationHealth struct {
	DestinationID uuid.UUID
	Name          string
	Health        string
	// AgentID is the agent that runs its maintenance, nil when none is set.
	AgentID *uuid.UUID
	// Retention and Check are nil when that maintenance is not on schedule.
	Retention *MaintenanceHealth
	Check     *MaintenanceHealth
}

// MaintenanceHealth is the state of one kind of maintenance of a
// destination.
type MaintenanceHealth struct {
	Overdue bool
	// LastSuccessAt is the end of its latest successful run, nil if none.
	LastSuccessAt *time.Time
	// StaleLimit is how long it may go without a success: the destination's
	// own overdue limit, else the limit derived from its schedule.
	StaleLimit time.Duration
	// StaleSince is when the staleness alerts reported it overdue, nil when
	// they did not.
	StaleSince *time.Time
}

// OverdueMaintenance is a retention sweep or integrity check that is overdue
// on a destination a machine runs the maintenance of.
type OverdueMaintenance struct {
	DestinationID uuid.UUID
	Name          string
	Kind          string // db.StaleKindRetention or db.StaleKindCheck
	LastSuccessAt *time.Time
}

// MachineHealth is the health of one agent: the worst of its enabled
// policies.
type MachineHealth struct {
	AgentID    uuid.UUID
	Name       string
	Online     bool
	LastSeenAt *time.Time
	Health     string
	// LastSuccessAt is the newest LastSuccessAt of its policies.
	LastSuccessAt *time.Time
	// Days holds the outcomes of its backups per UTC day, HealthDays
	// entries, oldest first.
	Days []DayJobActivity
	// Policies are its policies, worst first.
	Policies []PolicyHealth
	// OverdueMaintenance lists the overdue retention sweeps and integrity
	// checks of the destinations it runs the maintenance of, oldest success
	// first. Any of them makes the machine stale at least.
	OverdueMaintenance []OverdueMaintenance
}

// PolicyHealth is the health of one policy and the facts it was judged on.
type PolicyHealth struct {
	PolicyID  uuid.UUID
	Name      string
	Enabled   bool
	CreatedAt time.Time
	// ExpectedSince is when it started to be expected to back up, see
	// expectedSince.
	ExpectedSince time.Time
	Health        string
	// Running is true while one of its backups is queued or running.
	Running bool
	// RunningJobID is that backup, the one that runs before a queued one;
	// nil when Running is false.
	RunningJobID *uuid.UUID
	// LastSuccessAt is when its latest run saved a copy on any destination,
	// nil if none ever did.
	LastSuccessAt *time.Time
	// StaleLimit is how long it may go without a copy, 0 when not watched:
	// the policy's own overdue limit when it has one, else the limit
	// derived from its schedule (see policyStaleLimit).
	StaleLimit time.Duration
	// StaleSince is when the staleness alerts reported the policy overdue
	// (policies.stale_since), nil when they did not.
	StaleSince *time.Time
	// LastJob is its latest finished backup, nil if none finished.
	LastJob *HealthJob
	// FailingDestinations are the destinations whose runs of this policy
	// have failed since their last success, oldest failure first.
	FailingDestinations []FailingDestination
	// Unusual is its newest unusual snapshot no admin has reviewed yet, nil
	// when there is none (see internal/unusual).
	Unusual *UnusualSnapshot
	// FailedRestoreTest is the destination whose last restore test failed, the
	// oldest one when there are several, nil when there is none or the
	// policy's restore tests are off.
	FailedRestoreTest *FailedRestoreTest
}

// FailedRestoreTest is a destination a policy's backups could not be restored
// from at its last restore test. Only a later test clears it, not a backup.
type FailedRestoreTest struct {
	DestinationID uuid.UUID
	Name          string
	JobID         *uuid.UUID
	At            *time.Time
}

// UnusualSnapshot is a snapshot that looks very different from the usual ones
// of its policy.
type UnusualSnapshot struct {
	ID         uuid.UUID
	SnapshotAt time.Time
	// Finding is db.Snapshot.Unusual.
	Finding string
}

// HealthJob is a policy's latest finished backup.
type HealthJob struct {
	ID      uuid.UUID
	Status  string // "succeeded" or "failed"
	Partial bool
	EndedAt *time.Time
}

// FailingDestination is a destination whose runs of a policy keep failing.
type FailingDestination struct {
	DestinationID uuid.UUID
	Name          string
	// Since is the end of the first failed run after its last success.
	Since time.Time
	// Runs is the number of failed runs since then.
	Runs int64
}

// judgePolicy decides the health of a policy from its facts, at now.
func judgePolicy(p *PolicyHealth, now time.Time) string {
	if !p.Enabled {
		return HealthIdle
	}
	if p.LastJob != nil && p.LastJob.Status == "failed" && !p.LastJob.Partial {
		return HealthFailing
	}
	reference := p.ExpectedSince
	if p.LastSuccessAt != nil {
		reference = *p.LastSuccessAt
	}
	if p.StaleLimit > 0 && now.Sub(reference) > p.StaleLimit {
		return HealthStale
	}
	// The overdue alert fired and no copy was saved since: stale, even if
	// the limit changed meanwhile. A success after it clears it here at once,
	// before the alerts' own sweep does.
	if p.StaleSince != nil && (p.LastSuccessAt == nil || p.LastSuccessAt.Before(*p.StaleSince)) {
		return HealthStale
	}
	if (p.LastJob != nil && p.LastJob.Partial) || p.Unusual != nil || p.FailedRestoreTest != nil {
		return HealthWarning
	}
	if p.Running {
		return HealthRunning
	}
	if p.LastSuccessAt != nil {
		return HealthHealthy
	}
	return HealthIdle
}

// expectedSince is the reference of a policy, retention or check that has
// never succeeded: its creation, or when the overdue alerts last started
// counting (stale_watched_from), such as when a check was turned on for an
// old destination. One that did succeed is judged by that success alone: the
// alerts stay quiet for a while after a policy is enabled again, but without
// a recent copy the dashboard must not call it healthy.
func expectedSince(created time.Time, watchedFrom *time.Time) time.Time {
	if watchedFrom != nil {
		return *watchedFrom
	}
	return created
}

// maintenanceOverdue reports whether a destination's retention or check,
// expected to succeed since since, is overdue at now: no success within its
// limit, or reported overdue by the alerts with no success since (as
// judgePolicy does for backups).
func maintenanceOverdue(m *MaintenanceHealth, since, now time.Time) bool {
	reference := since
	if m.LastSuccessAt != nil {
		reference = *m.LastSuccessAt
	}
	if m.StaleLimit > 0 && now.Sub(reference) > m.StaleLimit {
		return true
	}
	return m.StaleSince != nil && (m.LastSuccessAt == nil || m.LastSuccessAt.Before(*m.StaleSince))
}

// judgeDestination decides the health of a destination's maintenance.
func judgeDestination(d *DestinationHealth) string {
	health := HealthIdle
	for _, m := range []*MaintenanceHealth{d.Retention, d.Check} {
		switch {
		case m == nil:
		case m.Overdue:
			return HealthStale
		case m.LastSuccessAt != nil:
			health = HealthHealthy
		}
	}
	return health
}

// worse reports whether health a is worse than b.
func worse(a, b string) bool { return healthRank[a] < healthRank[b] }

// GetHealth judges every live agent and its live policies at now. Schedules
// without CRON_TZ= are evaluated in location, as the scheduler does.
func (r *gormDashboardRepository) GetHealth(ctx context.Context, now time.Time, location *time.Location) (*FleetHealth, error) {
	d := r.db.WithContext(ctx)

	var agents []struct {
		ID         uuid.UUID
		Name       string
		Status     string
		LastSeenAt *time.Time
	}
	if err := d.Raw(`SELECT id, name, status, last_seen_at FROM agents WHERE deleted_at IS NULL`).
		Scan(&agents).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health agents: %w", err)
	}

	var policies []struct {
		ID               uuid.UUID
		AgentID          uuid.UUID
		Name             string
		Schedule         string
		Enabled          bool
		CreatedAt        time.Time
		StaleAfterHours  int
		StaleSince       *time.Time
		StaleWatchedFrom *time.Time
	}
	if err := d.Raw(`SELECT id, agent_id, name, schedule, enabled, created_at, stale_after_hours, stale_since,
		stale_watched_from
		FROM policies WHERE deleted_at IS NULL`).
		Scan(&policies).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health policies: %w", err)
	}

	// Latest finished backup of each policy. A window function rather than
	// MAX keeps the columns their types on SQLite.
	var lastJobs []struct {
		ID       uuid.UUID
		PolicyID uuid.UUID
		Status   string
		EndedAt  *time.Time
	}
	if err := d.Raw(`
		SELECT id, policy_id, status, ended_at FROM (
			SELECT id, policy_id, status, ended_at,
			       ROW_NUMBER() OVER (PARTITION BY policy_id ORDER BY created_at DESC, id DESC) AS rn
			FROM jobs
			WHERE type = 'backup' AND policy_id IS NOT NULL AND status IN ('succeeded', 'failed')
		) ranked WHERE rn = 1`).Scan(&lastJobs).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health last jobs: %w", err)
	}
	jobIDs := make([]uuid.UUID, len(lastJobs))
	for i, j := range lastJobs {
		jobIDs[i] = j.ID
	}
	results, err := (&gormJobRepository{db: r.db}).CountDestinationResults(ctx, jobIDs)
	if err != nil {
		return nil, fmt.Errorf("dashboard: health: %w", err)
	}

	// Latest run of each policy that saved a copy on any destination.
	var lastCopies []struct {
		PolicyID uuid.UUID
		EndedAt  time.Time
	}
	if err := d.Raw(`
		SELECT policy_id, ended_at FROM (
			SELECT jobs.policy_id AS policy_id, jd.ended_at AS ended_at,
			       ROW_NUMBER() OVER (PARTITION BY jobs.policy_id ORDER BY jd.ended_at DESC) AS rn
			FROM job_destinations jd JOIN jobs ON jobs.id = jd.job_id
			WHERE jobs.type = 'backup' AND jobs.policy_id IS NOT NULL
			  AND jd.status = 'succeeded' AND jd.ended_at IS NOT NULL
		) ranked WHERE rn = 1`).Scan(&lastCopies).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health last copies: %w", err)
	}

	// Failed runs with no later success on the same policy and destination:
	// the current failing streak of each pair. Only destinations the policy
	// still uses count.
	var failing []struct {
		PolicyID      uuid.UUID
		DestinationID uuid.UUID
		Name          string
		EndedAt       time.Time
		Runs          int64
	}
	if err := d.Raw(`
		SELECT policy_id, destination_id, name, ended_at, runs FROM (
			SELECT jobs.policy_id AS policy_id, jd.destination_id AS destination_id, dest.name AS name,
			       jd.ended_at AS ended_at,
			       ROW_NUMBER() OVER (PARTITION BY jobs.policy_id, jd.destination_id ORDER BY jd.ended_at ASC) AS rn,
			       COUNT(*) OVER (PARTITION BY jobs.policy_id, jd.destination_id) AS runs
			FROM job_destinations jd
			JOIN jobs ON jobs.id = jd.job_id
			JOIN destinations dest ON dest.id = jd.destination_id AND dest.deleted_at IS NULL
			JOIN policy_destinations pd ON pd.policy_id = jobs.policy_id AND pd.destination_id = jd.destination_id
			WHERE jobs.type = 'backup' AND jd.status = 'failed' AND jd.ended_at IS NOT NULL
			  AND NOT EXISTS (
				SELECT 1 FROM job_destinations later
				JOIN jobs lj ON lj.id = later.job_id
				WHERE lj.policy_id = jobs.policy_id AND later.destination_id = jd.destination_id
				  AND later.status = 'succeeded' AND later.ended_at > jd.ended_at)
		) streaks WHERE rn = 1`).Scan(&failing).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health failing destinations: %w", err)
	}

	destinations, err := r.destinationHealth(ctx, now, location)
	if err != nil {
		return nil, err
	}

	var running []struct{ ID, PolicyID uuid.UUID }
	if err := d.Raw(`SELECT id, policy_id FROM jobs
		WHERE type = 'backup' AND policy_id IS NOT NULL AND status IN ('pending', 'waiting', 'running')
		ORDER BY CASE WHEN status = 'running' THEN 0 ELSE 1 END, created_at`).
		Scan(&running).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health running: %w", err)
	}

	var unusual []struct {
		ID         uuid.UUID
		PolicyID   uuid.UUID
		SnapshotAt time.Time
		Unusual    string
	}
	if err := d.Raw(`
		SELECT id, policy_id, snapshot_at, unusual FROM (
			SELECT id, policy_id, snapshot_at, unusual,
			       ROW_NUMBER() OVER (PARTITION BY policy_id ORDER BY snapshot_at DESC) AS rn
			FROM snapshots
			WHERE policy_id IS NOT NULL AND unusual <> '' AND unusual_accepted_at IS NULL
		) ranked WHERE rn = 1`).Scan(&unusual).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health unusual: %w", err)
	}

	var failedTests []struct {
		PolicyID      uuid.UUID
		DestinationID uuid.UUID
		Name          string
		JobID         *uuid.UUID
		At            *time.Time
	}
	if err := d.Raw(`
		SELECT pd.policy_id, pd.destination_id, d.name,
		       pd.last_restore_test_job_id AS job_id, pd.last_restore_test_at AS at
		FROM policy_destinations pd
		JOIN policies p ON p.id = pd.policy_id AND p.deleted_at IS NULL
		JOIN destinations d ON d.id = pd.destination_id AND d.deleted_at IS NULL AND d.enabled = ?
		WHERE p.restore_test_mode <> ? AND pd.last_restore_test_status = ?
		ORDER BY pd.last_restore_test_at, d.name`, true, restoretest.ModeOff, restoretest.StatusFailed).
		Scan(&failedTests).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health restore tests: %w", err)
	}

	days, err := r.backupDaysByAgent(ctx, now)
	if err != nil {
		return nil, err
	}

	// Assemble: facts per policy, then the verdicts.
	byPolicy := make(map[uuid.UUID]*PolicyHealth, len(policies))
	byAgent := make(map[uuid.UUID][]*PolicyHealth)
	for _, p := range policies {
		ph := &PolicyHealth{
			PolicyID:      p.ID,
			Name:          p.Name,
			Enabled:       p.Enabled,
			CreatedAt:     p.CreatedAt,
			ExpectedSince: expectedSince(p.CreatedAt, p.StaleWatchedFrom),
		}
		if p.Enabled {
			ph.StaleLimit = policyStaleLimit(p.StaleAfterHours, p.Schedule, location, now)
			ph.StaleSince = p.StaleSince
		}
		byPolicy[p.ID] = ph
		byAgent[p.AgentID] = append(byAgent[p.AgentID], ph)
	}
	for _, j := range lastJobs {
		if ph := byPolicy[j.PolicyID]; ph != nil {
			ph.LastJob = &HealthJob{ID: j.ID, Status: j.Status, EndedAt: j.EndedAt, Partial: results[j.ID].Partial(j.Status)}
		}
	}
	for _, c := range lastCopies {
		if ph := byPolicy[c.PolicyID]; ph != nil {
			at := c.EndedAt
			ph.LastSuccessAt = &at
		}
	}
	for _, f := range failing {
		if ph := byPolicy[f.PolicyID]; ph != nil {
			ph.FailingDestinations = append(ph.FailingDestinations, FailingDestination{
				DestinationID: f.DestinationID, Name: f.Name, Since: f.EndedAt, Runs: f.Runs,
			})
		}
	}
	for _, j := range running {
		if ph := byPolicy[j.PolicyID]; ph != nil && !ph.Running {
			ph.Running = true
			ph.RunningJobID = &j.ID
		}
	}

	for _, u := range unusual {
		if ph := byPolicy[u.PolicyID]; ph != nil {
			ph.Unusual = &UnusualSnapshot{ID: u.ID, SnapshotAt: u.SnapshotAt, Finding: u.Unusual}
		}
	}
	for _, f := range failedTests {
		if ph := byPolicy[f.PolicyID]; ph != nil && ph.FailedRestoreTest == nil {
			ph.FailedRestoreTest = &FailedRestoreTest{DestinationID: f.DestinationID, Name: f.Name, JobID: f.JobID, At: f.At}
		}
	}

	// Overdue maintenance per machine that runs it.
	overdueByAgent := make(map[uuid.UUID][]OverdueMaintenance)
	for _, d := range destinations {
		if d.AgentID == nil {
			continue
		}
		for _, m := range []struct {
			kind string
			h    *MaintenanceHealth
		}{{db.StaleKindRetention, d.Retention}, {db.StaleKindCheck, d.Check}} {
			if m.h != nil && m.h.Overdue {
				overdueByAgent[*d.AgentID] = append(overdueByAgent[*d.AgentID], OverdueMaintenance{
					DestinationID: d.DestinationID, Name: d.Name, Kind: m.kind, LastSuccessAt: m.h.LastSuccessAt,
				})
			}
		}
	}

	health := &FleetHealth{Machines: make([]MachineHealth, 0, len(agents)), Destinations: destinations}
	for _, a := range agents {
		m := MachineHealth{
			AgentID:    a.ID,
			Name:       a.Name,
			Online:     a.Status == "online",
			LastSeenAt: a.LastSeenAt,
			Health:     HealthIdle,
			Days:       days[a.ID],
			Policies:   make([]PolicyHealth, 0, len(byAgent[a.ID])),
		}
		if m.Days == nil {
			m.Days = emptyHealthDays(now)
		}
		for _, ph := range byAgent[a.ID] {
			slices.SortFunc(ph.FailingDestinations, func(x, y FailingDestination) int {
				if c := x.Since.Compare(y.Since); c != 0 {
					return c
				}
				return strings.Compare(x.Name, y.Name)
			})
			ph.Health = judgePolicy(ph, now)
			if ph.Enabled && worse(ph.Health, m.Health) {
				m.Health = ph.Health
			}
			if ph.LastSuccessAt != nil && (m.LastSuccessAt == nil || ph.LastSuccessAt.After(*m.LastSuccessAt)) {
				m.LastSuccessAt = ph.LastSuccessAt
			}
			m.Policies = append(m.Policies, *ph)
		}
		slices.SortFunc(m.Policies, func(x, y PolicyHealth) int {
			if c := healthRank[x.Health] - healthRank[y.Health]; c != 0 {
				return c
			}
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
		m.OverdueMaintenance = overdueByAgent[a.ID]
		slices.SortFunc(m.OverdueMaintenance, func(x, y OverdueMaintenance) int {
			if c := compareOptionalTime(x.LastSuccessAt, y.LastSuccessAt); c != 0 {
				return c
			}
			if c := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); c != 0 {
				return c
			}
			return strings.Compare(x.Kind, y.Kind)
		})
		if len(m.OverdueMaintenance) > 0 && worse(HealthStale, m.Health) {
			m.Health = HealthStale
		}
		health.Machines = append(health.Machines, m)
	}
	slices.SortFunc(health.Machines, func(x, y MachineHealth) int {
		if c := healthRank[x.Health] - healthRank[y.Health]; c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return health, nil
}

// compareOptionalTime orders times oldest first, nil (never) before any.
func compareOptionalTime(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return a.Compare(*b)
}

// destinationHealth judges the retention sweeps and integrity checks of
// every live destination that has them on schedule, worst first. A
// destination is watched under the conditions of the staleness alerts, and
// its limit is its own overdue limit or the one derived from its schedule:
// like a policy's, an alert switched off silences the alert, not the
// dashboard.
func (r *gormDashboardRepository) destinationHealth(ctx context.Context, now time.Time, location *time.Location) ([]DestinationHealth, error) {
	var dests []struct {
		ID                        uuid.UUID
		Name                      string
		Enabled                   bool
		CreatedAt                 time.Time
		RetentionAgentID          *uuid.UUID
		RetentionEnabled          bool
		AppendOnly                bool
		RetentionSchedule         string
		RetentionStaleAfterHours  int
		RetentionStaleSince       *time.Time
		RetentionStaleWatchedFrom *time.Time
		CheckEnabled              bool
		CheckSchedule             string
		CheckStaleAfterHours      int
		CheckStaleSince           *time.Time
		CheckStaleWatchedFrom     *time.Time
	}
	if err := r.db.WithContext(ctx).Raw(`SELECT id, name, enabled, created_at, retention_agent_id,
		retention_enabled, append_only, retention_schedule, retention_stale_after_hours, retention_stale_since,
		retention_stale_watched_from, check_stale_watched_from,
		check_enabled, check_schedule, check_stale_after_hours, check_stale_since
		FROM destinations WHERE deleted_at IS NULL`).Scan(&dests).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health destinations: %w", err)
	}

	jobs := &gormJobRepository{db: r.db}
	lastRetention, err := jobs.LastSucceededByDestination(ctx, db.StaleKindRetention)
	if err != nil {
		return nil, fmt.Errorf("dashboard: health: %w", err)
	}
	lastCheck, err := jobs.LastSucceededByDestination(ctx, db.StaleKindCheck)
	if err != nil {
		return nil, fmt.Errorf("dashboard: health: %w", err)
	}
	lastOf := func(runs map[uuid.UUID]LastRun, id uuid.UUID) *time.Time {
		run, ok := runs[id]
		if !ok {
			return nil
		}
		at := run.EndedAt
		return &at
	}

	out := make([]DestinationHealth, 0, len(dests))
	for _, d := range dests {
		dh := DestinationHealth{DestinationID: d.ID, Name: d.Name, AgentID: d.RetentionAgentID}
		if d.Enabled && d.RetentionEnabled && !d.AppendOnly && d.RetentionSchedule != "" {
			dh.Retention = &MaintenanceHealth{
				LastSuccessAt: lastOf(lastRetention, d.ID),
				StaleLimit:    policyStaleLimit(d.RetentionStaleAfterHours, d.RetentionSchedule, location, now),
				StaleSince:    d.RetentionStaleSince,
			}
			dh.Retention.Overdue = maintenanceOverdue(dh.Retention, expectedSince(d.CreatedAt, d.RetentionStaleWatchedFrom), now)
		}
		if d.Enabled && d.CheckEnabled && d.CheckSchedule != "" {
			dh.Check = &MaintenanceHealth{
				LastSuccessAt: lastOf(lastCheck, d.ID),
				StaleLimit:    policyStaleLimit(d.CheckStaleAfterHours, d.CheckSchedule, location, now),
				StaleSince:    d.CheckStaleSince,
			}
			dh.Check.Overdue = maintenanceOverdue(dh.Check, expectedSince(d.CreatedAt, d.CheckStaleWatchedFrom), now)
		}
		if dh.Retention == nil && dh.Check == nil {
			continue
		}
		dh.Health = judgeDestination(&dh)
		out = append(out, dh)
	}
	slices.SortFunc(out, func(x, y DestinationHealth) int {
		if c := healthRank[x.Health] - healthRank[y.Health]; c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out, nil
}

// healthWindowStart is the first UTC day of the HealthDays window ending on
// the day of now.
func healthWindowStart(now time.Time) time.Time {
	return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(HealthDays - 1))
}

// emptyHealthDays is a HealthDays window without any backup.
func emptyHealthDays(now time.Time) []DayJobActivity {
	start := healthWindowStart(now)
	out := make([]DayJobActivity, HealthDays)
	for i := range out {
		out[i].Date = start.AddDate(0, 0, i).Format("2006-01-02")
	}
	return out
}

// backupDaysByAgent counts each agent's finished backups per UTC day over
// the HealthDays window ending on the day of now, partial successes within
// the failed ones. Agents without a backup in the window are absent.
func (r *gormDashboardRepository) backupDaysByAgent(ctx context.Context, now time.Time) (map[uuid.UUID][]DayJobActivity, error) {
	start := healthWindowStart(now)
	dateExpr := r.dateColExpr("created_at")
	var rows []struct {
		AgentID   uuid.UUID
		Date      string
		Status    string
		IsPartial int64
		Count     int64
	}
	if err := r.db.WithContext(ctx).Raw(fmt.Sprintf(`
		SELECT agent_id, %[1]s AS date, status,
		       CASE WHEN status = 'failed' AND EXISTS (
		           SELECT 1 FROM job_destinations jd WHERE jd.job_id = jobs.id AND jd.status = 'succeeded')
		       THEN 1 ELSE 0 END AS is_partial,
		       COUNT(*) AS count
		FROM jobs
		WHERE type = 'backup' AND created_at >= ? AND status IN ('succeeded', 'failed')
		GROUP BY agent_id, %[1]s, status, is_partial
	`, dateExpr), start).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health days: %w", err)
	}

	out := make(map[uuid.UUID][]DayJobActivity)
	for _, row := range rows {
		days, ok := out[row.AgentID]
		if !ok {
			days = emptyHealthDays(now)
			out[row.AgentID] = days
		}
		i := slices.IndexFunc(days, func(d DayJobActivity) bool { return d.Date == row.Date })
		if i < 0 {
			continue // a job stamped after now: not in the window
		}
		if row.Status == "succeeded" {
			days[i].Succeeded += row.Count
			continue
		}
		days[i].Failed += row.Count
		if row.IsPartial == 1 {
			days[i].Partial += row.Count
		}
	}
	return out, nil
}
