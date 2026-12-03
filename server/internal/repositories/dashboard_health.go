package repositories

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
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
	// destination (a partial success).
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

// policyStaleLimit is the staleness limit of a policy whose overdue alert
// setting is setting (db.StaleOff, db.StaleAuto or hours): the hours it was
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

// FleetHealth is the health of every machine, worst first.
type FleetHealth struct {
	Machines []MachineHealth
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
}

// PolicyHealth is the health of one policy and the facts it was judged on.
type PolicyHealth struct {
	PolicyID  uuid.UUID
	Name      string
	Enabled   bool
	CreatedAt time.Time
	Health    string
	// Running is true while one of its backups is queued or running.
	Running bool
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
	reference := p.CreatedAt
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
	if p.LastJob != nil && p.LastJob.Partial {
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
		ID              uuid.UUID
		AgentID         uuid.UUID
		Name            string
		Schedule        string
		Enabled         bool
		CreatedAt       time.Time
		StaleAfterHours int
		StaleSince      *time.Time
	}
	if err := d.Raw(`SELECT id, agent_id, name, schedule, enabled, created_at, stale_after_hours, stale_since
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

	var running []uuid.UUID
	if err := d.Raw(`SELECT DISTINCT policy_id FROM jobs
		WHERE type = 'backup' AND policy_id IS NOT NULL AND status IN ('pending', 'waiting', 'running')`).
		Scan(&running).Error; err != nil {
		return nil, fmt.Errorf("dashboard: health running: %w", err)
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
			PolicyID:  p.ID,
			Name:      p.Name,
			Enabled:   p.Enabled,
			CreatedAt: p.CreatedAt,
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
	for _, id := range running {
		if ph := byPolicy[id]; ph != nil {
			ph.Running = true
		}
	}

	health := &FleetHealth{Machines: make([]MachineHealth, 0, len(agents))}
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
