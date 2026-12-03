package repositories

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

// Backup calendar: a year of backups at a glance, one entry per UTC day, for
// the whole fleet or one agent, policy or destination.

// MaxCalendarDays bounds the calendar window: 53 weeks, so a year-long grid
// that starts on a week boundary always fits.
const MaxCalendarDays = 371

// CalendarScope narrows the calendar to one agent, policy or destination; the
// zero value is the whole fleet. At most one field is set.
type CalendarScope struct {
	AgentID       *uuid.UUID
	PolicyID      *uuid.UUID
	DestinationID *uuid.UUID
}

// CalendarDay is one UTC day of backups.
type CalendarDay struct {
	Date string // "YYYY-MM-DD"
	// Succeeded and Failed count finished backups; Partial counts the failed
	// ones that still saved a copy on a destination (part of Failed). For a
	// destination they count that destination's own results.
	Succeeded int64
	Failed    int64
	Partial   int64
	// Running counts backups created that day that are queued or running.
	Running int64
	// Missed counts the policies whose schedule fired that day without any
	// backup being created.
	Missed int64
	// Bytes is the data the day's successful runs added.
	Bytes int64
}

// BackupCalendar is the calendar of a scope.
type BackupCalendar struct {
	// Since is when the scope began (the agent, policy or destination was
	// created; for the fleet, the first agent), nil when unknown.
	Since *time.Time
	Days  []CalendarDay // oldest first, the last one today
}

// GetCalendar counts backups per UTC day over the last days days for scope,
// and the scheduled runs that never happened. Schedules without CRON_TZ=
// are evaluated in location, as the scheduler does. A scope whose agent,
// policy or destination does not exist returns ErrNotFound.
func (r *gormDashboardRepository) GetCalendar(ctx context.Context, scope CalendarScope, days int, now time.Time, location *time.Location) (*BackupCalendar, error) {
	if days < 1 || days > MaxCalendarDays {
		return nil, fmt.Errorf("dashboard: calendar window of %d days is outside 1 to %d", days, MaxCalendarDays)
	}
	d := r.db.WithContext(ctx)
	today := now.UTC().Truncate(24 * time.Hour)
	start := today.AddDate(0, 0, -(days - 1))

	cal := &BackupCalendar{Days: make([]CalendarDay, days)}
	index := make(map[string]int, days)
	for i := range cal.Days {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		cal.Days[i].Date = date
		index[date] = i
	}

	since, err := r.calendarSince(d, scope)
	if err != nil {
		return nil, err
	}
	cal.Since = since

	// Backups of the scope created in the window. For a destination the
	// outcome is that destination's own result, so a partial run counts as
	// a success where it landed and a failure where it did not.
	dateExpr := r.dateColExpr("jobs.created_at")
	var rows []struct {
		Date      string
		Status    string
		IsPartial int64
		Count     int64
	}
	var q *gorm.DB
	if scope.DestinationID != nil {
		q = d.Raw(fmt.Sprintf(`
			SELECT %[1]s AS date, jd.status AS status, 0 AS is_partial, COUNT(*) AS count
			FROM job_destinations jd JOIN jobs ON jobs.id = jd.job_id
			WHERE jobs.type = 'backup' AND jobs.created_at >= ? AND jd.destination_id = ?
			GROUP BY %[1]s, jd.status`, dateExpr), start, *scope.DestinationID)
	} else {
		where, args := calendarJobScope(scope)
		q = d.Raw(fmt.Sprintf(`
			SELECT %[1]s AS date, jobs.status AS status,
			       CASE WHEN jobs.status = 'failed' AND EXISTS (
			           SELECT 1 FROM job_destinations jd WHERE jd.job_id = jobs.id AND jd.status = 'succeeded')
			       THEN 1 ELSE 0 END AS is_partial,
			       COUNT(*) AS count
			FROM jobs
			WHERE jobs.type = 'backup' AND jobs.created_at >= ?%[2]s
			GROUP BY %[1]s, jobs.status, is_partial`, dateExpr, where), append([]any{start}, args...)...)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("dashboard: calendar jobs: %w", err)
	}
	for _, row := range rows {
		i, ok := index[row.Date]
		if !ok {
			continue
		}
		day := &cal.Days[i]
		switch row.Status {
		case "succeeded":
			day.Succeeded += row.Count
		case "failed":
			day.Failed += row.Count
			if row.IsPartial == 1 {
				day.Partial += row.Count
			}
		case "pending", "waiting", "running":
			day.Running += row.Count
		}
	}

	// Bytes added by the scope's successful runs, on the day of their job.
	var sizeRows []struct {
		Date  string
		Bytes int64
	}
	sizeWhere, sizeArgs := calendarJobScope(scope)
	if scope.DestinationID != nil {
		sizeWhere, sizeArgs = " AND jd.destination_id = ?", []any{*scope.DestinationID}
	}
	if err := d.Raw(fmt.Sprintf(`
		SELECT %[1]s AS date, COALESCE(SUM(jd.size_bytes), 0) AS bytes
		FROM job_destinations jd JOIN jobs ON jobs.id = jd.job_id
		WHERE jobs.type = 'backup' AND jd.status = 'succeeded' AND jobs.created_at >= ?%[2]s
		GROUP BY %[1]s`, dateExpr, sizeWhere), append([]any{start}, sizeArgs...)...).Scan(&sizeRows).Error; err != nil {
		return nil, fmt.Errorf("dashboard: calendar bytes: %w", err)
	}
	for _, row := range sizeRows {
		if i, ok := index[row.Date]; ok {
			cal.Days[i].Bytes = row.Bytes
		}
	}

	if err := r.countMissed(d, cal, index, scope, start, now, location); err != nil {
		return nil, err
	}
	return cal, nil
}

// calendarJobScope is the condition on jobs of an agent or policy scope, to
// append to a WHERE clause.
func calendarJobScope(scope CalendarScope) (string, []any) {
	switch {
	case scope.PolicyID != nil:
		return " AND jobs.policy_id = ?", []any{*scope.PolicyID}
	case scope.AgentID != nil:
		return " AND jobs.agent_id = ?", []any{*scope.AgentID}
	case scope.DestinationID != nil:
		return " AND EXISTS (SELECT 1 FROM job_destinations sd WHERE sd.job_id = jobs.id AND sd.destination_id = ?)", []any{*scope.DestinationID}
	}
	return "", nil
}

// calendarSince returns when the scope began, ErrNotFound when its agent,
// policy or destination does not exist.
func (r *gormDashboardRepository) calendarSince(d *gorm.DB, scope CalendarScope) (*time.Time, error) {
	var table string
	var id uuid.UUID
	switch {
	case scope.PolicyID != nil:
		table, id = "policies", *scope.PolicyID
	case scope.AgentID != nil:
		table, id = "agents", *scope.AgentID
	case scope.DestinationID != nil:
		table, id = "destinations", *scope.DestinationID
	default:
		// The fleet began with its first machine. ORDER BY rather than MIN
		// keeps the column its type on SQLite.
		var first []struct{ CreatedAt time.Time }
		if err := d.Raw(`SELECT created_at FROM agents WHERE deleted_at IS NULL ORDER BY created_at ASC LIMIT 1`).
			Scan(&first).Error; err != nil {
			return nil, fmt.Errorf("dashboard: calendar since: %w", err)
		}
		if len(first) == 0 {
			return nil, nil
		}
		return &first[0].CreatedAt, nil
	}
	var rows []struct{ CreatedAt time.Time }
	// table is one of three constants above, never user input.
	if err := d.Raw("SELECT created_at FROM "+table+" WHERE id = ? AND deleted_at IS NULL", id).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("dashboard: calendar since: %w", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0].CreatedAt, nil
}

// countMissed adds to each day of cal the enabled policies of scope whose
// schedule fired that day, after the policy was created and before now,
// without any backup of it being created that day.
func (r *gormDashboardRepository) countMissed(d *gorm.DB, cal *BackupCalendar, index map[string]int, scope CalendarScope, start, now time.Time, location *time.Location) error {
	q := d.Table("policies").Select("policies.id, policies.schedule, policies.created_at").
		Where("policies.deleted_at IS NULL AND policies.enabled = ?", true)
	switch {
	case scope.PolicyID != nil:
		q = q.Where("policies.id = ?", *scope.PolicyID)
	case scope.AgentID != nil:
		q = q.Where("policies.agent_id = ?", *scope.AgentID)
	case scope.DestinationID != nil:
		q = q.Where("EXISTS (SELECT 1 FROM policy_destinations pd WHERE pd.policy_id = policies.id AND pd.destination_id = ?)", *scope.DestinationID)
	}
	var policies []struct {
		ID        uuid.UUID
		Schedule  string
		CreatedAt time.Time
	}
	if err := q.Scan(&policies).Error; err != nil {
		return fmt.Errorf("dashboard: calendar policies: %w", err)
	}
	if len(policies) == 0 {
		return nil
	}

	ids := make([]uuid.UUID, len(policies))
	for i, p := range policies {
		ids[i] = p.ID
	}
	dateExpr := r.dateColExpr("created_at")
	var ran []struct {
		PolicyID uuid.UUID
		Date     string
	}
	if err := d.Raw(fmt.Sprintf(`SELECT DISTINCT policy_id, %s AS date FROM jobs
		WHERE type = 'backup' AND created_at >= ? AND policy_id IN ?`, dateExpr), start, ids).
		Scan(&ran).Error; err != nil {
		return fmt.Errorf("dashboard: calendar runs: %w", err)
	}
	ranOn := make(map[uuid.UUID]map[string]bool, len(policies))
	for _, row := range ran {
		if ranOn[row.PolicyID] == nil {
			ranOn[row.PolicyID] = map[string]bool{}
		}
		ranOn[row.PolicyID][row.Date] = true
	}

	for _, p := range policies {
		from := start
		if p.CreatedAt.After(from) {
			from = p.CreatedAt
		}
		for _, date := range firingDays(p.Schedule, from, now, location) {
			if i, ok := index[date]; ok && !ranOn[p.ID][date] {
				cal.Days[i].Missed++
			}
		}
	}
	return nil
}

// firingDays lists the UTC days on which schedule fires at least once after
// from and before now, evaluating it in location. It asks the schedule for
// one firing per day at most, so a schedule that fires every minute costs
// as little as a daily one. An unparseable schedule fires on no day.
func firingDays(schedule string, from, now time.Time, location *time.Location) []string {
	sched, err := cron.ParseStandard(schedule)
	if err != nil {
		return nil
	}
	var days []string
	t := from.In(location)
	for {
		next := sched.Next(t)
		if next.IsZero() || !next.Before(now) {
			return days
		}
		day := next.UTC().Truncate(24 * time.Hour)
		days = append(days, day.Format("2006-01-02"))
		// Skip to the end of that UTC day: the next firing is on a later day.
		t = day.Add(24*time.Hour - time.Nanosecond).In(location)
	}
}
