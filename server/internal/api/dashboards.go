package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	"github.com/arkeep-io/arkeep/server/internal/unusual"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// DashboardHandler serves the aggregated statistics endpoint used by the
// dashboard page. It delegates the computation to DashboardRepository, except
// for the restore tests: whether one is overdue depends on its cron schedule.
type DashboardHandler struct {
	repo     repositories.DashboardRepository
	policies repositories.PolicyRepository
	logger   *zap.Logger
	// selfBackup adds the server's own backup to the fleet health of an
	// admin session. Optional.
	selfBackup interface {
		Status(ctx context.Context) (selfbackup.Status, error)
	}
}

// NewDashboardHandler creates a new DashboardHandler.
func NewDashboardHandler(repo repositories.DashboardRepository, policies repositories.PolicyRepository, logger *zap.Logger) *DashboardHandler {
	return &DashboardHandler{
		repo:     repo,
		policies: policies,
		logger:   logger.Named("dashboard_handler"),
	}
}

// -----------------------------------------------------------------------------
// Response types
// -----------------------------------------------------------------------------

// dayJobActivityResponse is the per-day job counts for the activity chart.
// Partial counts the failed jobs that still succeeded on at least one
// destination; it is part of Failed.
type dayJobActivityResponse struct {
	Date      string `json:"date"` // "YYYY-MM-DD"
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
	Partial   int64  `json:"partial"`
}

// daySizeActivityResponse is the per-day backed-up size for the size chart.
type daySizeActivityResponse struct {
	Date      string `json:"date"` // "YYYY-MM-DD"
	SizeBytes int64  `json:"size_bytes"`
}

// dashboardResponse is the full payload returned by GET /api/v1/dashboard.
// All fields are computed server-side so the frontend never needs to paginate
// through large lists to derive aggregate values.
type dashboardResponse struct {
	// Agents
	AgentsTotal  int64 `json:"agents_total"`
	AgentsOnline int64 `json:"agents_online"`

	// Policies
	PoliciesTotal  int64 `json:"policies_total"`
	PoliciesActive int64 `json:"policies_active"`

	// Jobs today (UTC calendar day)
	JobsTodayTotal     int64 `json:"jobs_today_total"`
	JobsTodaySucceeded int64 `json:"jobs_today_succeeded"`
	JobsTodayFailed    int64 `json:"jobs_today_failed"`

	// Snapshots (all time)
	SnapshotsTotal     int64 `json:"snapshots_total"`
	SnapshotsTotalSize int64 `json:"snapshots_total_size"` // bytes

	// Integrity checks over destinations with checks enabled (issue #307)
	ChecksEnabled int64 `json:"checks_enabled"`
	ChecksFailed  int64 `json:"checks_failed"`

	// Restore tests over the enabled policies that have them on (ADR 0033)
	restoreTestCounts

	// 7-day activity arrays (index 0 = 6 days ago, index 6 = today)
	JobActivity  []dayJobActivityResponse  `json:"job_activity"`
	SizeActivity []daySizeActivityResponse `json:"size_activity"`
}

// restoreTestCounts counts the policies with restore tests on, and among them,
// each once, those whose last test failed, those without a test that passed for
// longer than their schedule allows, and those whose last test left something
// out.
type restoreTestCounts struct {
	Enabled    int `json:"restore_tests_enabled"`
	Failed     int `json:"restore_tests_failed"`
	Overdue    int `json:"restore_tests_overdue"`
	Incomplete int `json:"restore_tests_incomplete"`
}

// -----------------------------------------------------------------------------
// Handlers
// -----------------------------------------------------------------------------

// Get handles GET /api/v1/dashboard.
// Returns all aggregated statistics in a single response so the dashboard
// page requires only one round-trip.
func (h *DashboardHandler) Get(w http.ResponseWriter, r *http.Request) {
	stats, err := h.repo.GetStats(r.Context())
	if err != nil {
		h.logger.Error("failed to compute dashboard stats", zap.Error(err))
		ErrInternal(w)
		return
	}
	restoreTests, err := h.restoreTests(r.Context())
	if err != nil {
		h.logger.Error("failed to count the restore tests", zap.Error(err))
		ErrInternal(w)
		return
	}

	jobActivity, sizeActivity := activityResponses(stats.JobActivity, stats.SizeActivity)

	Ok(w, dashboardResponse{
		AgentsTotal:        stats.AgentsTotal,
		AgentsOnline:       stats.AgentsOnline,
		PoliciesTotal:      stats.PoliciesTotal,
		PoliciesActive:     stats.PoliciesActive,
		JobsTodayTotal:     stats.JobsTodayTotal,
		JobsTodaySucceeded: stats.JobsTodaySucceeded,
		JobsTodayFailed:    stats.JobsTodayFailed,
		SnapshotsTotal:     stats.SnapshotsTotal,
		SnapshotsTotalSize: stats.SnapshotsTotalSize,
		ChecksEnabled:      stats.ChecksEnabled,
		ChecksFailed:       stats.ChecksFailed,
		restoreTestCounts:  restoreTests,
		JobActivity:        jobActivity,
		SizeActivity:       sizeActivity,
	})
}

// restoreTests counts the restore test results of the policies.
func (h *DashboardHandler) restoreTests(ctx context.Context) (restoreTestCounts, error) {
	policies, err := h.policies.ListWithRestoreTests(ctx)
	if err != nil {
		return restoreTestCounts{}, err
	}
	ids := make([]uuid.UUID, len(policies))
	for i := range policies {
		ids[i] = policies[i].ID
	}
	destinations, err := h.policies.ListDestinationsByPolicies(ctx, ids)
	if err != nil {
		return restoreTestCounts{}, err
	}

	now := time.Now()
	counts := restoreTestCounts{Enabled: len(policies)}
	for i := range policies {
		var p policyResponse
		p.setRestoreTests(&policies[i], destinations[policies[i].ID], now)
		switch {
		case p.LastRestoreTestStatus == restoretest.StatusFailed:
			counts.Failed++
		case p.RestoreTestOverdue:
			counts.Overdue++
		case p.LastRestoreTestStatus != "" && p.LastRestoreTestStatus != restoretest.StatusPassed:
			counts.Incomplete++
		}
	}
	return counts, nil
}

// activityResponse is the payload of GET /api/v1/dashboard/activity.
type activityResponse struct {
	Days         int                       `json:"days"`
	JobActivity  []dayJobActivityResponse  `json:"job_activity"`  // index 0 = oldest, last = today
	SizeActivity []daySizeActivityResponse `json:"size_activity"` // same days as job_activity
}

// Activity handles GET /api/v1/dashboard/activity?days=N: job outcomes and
// bytes added per UTC day over the last N days (default 7, at most
// repositories.MaxActivityDays), for the dashboard charts and their range
// toggle. It is read-only and open to every signed-in user, like the
// dashboard itself.
func (h *DashboardHandler) Activity(w http.ResponseWriter, r *http.Request) {
	days := repositories.DefaultActivityDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > repositories.MaxActivityDays {
			ErrBadRequest(w, fmt.Sprintf("days must be a whole number from 1 to %d", repositories.MaxActivityDays))
			return
		}
		days = n
	}

	activity, err := h.repo.GetActivity(r.Context(), days)
	if err != nil {
		h.logger.Error("failed to compute dashboard activity", zap.Error(err))
		ErrInternal(w)
		return
	}

	jobActivity, sizeActivity := activityResponses(activity.Jobs, activity.Size)
	Ok(w, activityResponse{Days: days, JobActivity: jobActivity, SizeActivity: sizeActivity})
}

// activityResponses converts the repository's per-day rows to their JSON shape.
func activityResponses(jobs []repositories.DayJobActivity, size []repositories.DaySizeActivity) ([]dayJobActivityResponse, []daySizeActivityResponse) {
	jobActivity := make([]dayJobActivityResponse, len(jobs))
	for i, d := range jobs {
		jobActivity[i] = dayJobActivityResponse{
			Date:      d.Date,
			Succeeded: d.Succeeded,
			Failed:    d.Failed,
			Partial:   d.Partial,
		}
	}

	sizeActivity := make([]daySizeActivityResponse, len(size))
	for i, d := range size {
		sizeActivity[i] = daySizeActivityResponse{
			Date:      d.Date,
			SizeBytes: d.SizeBytes,
		}
	}
	return jobActivity, sizeActivity
}

// fleetHealthResponse is the payload of GET /api/v1/dashboard/health.
type fleetHealthResponse struct {
	GeneratedAt string                  `json:"generated_at"`
	Days        int                     `json:"days"` // length of every machine's days
	Machines    []machineHealthResponse `json:"machines"`
	// Destinations with retention or a check on schedule, worst first.
	Destinations []destinationHealthResponse `json:"destinations"`
	// ServerBackup is the server's own backup (ADR 0100), only for an admin
	// signed in with a session, like the self-backup settings; absent
	// otherwise.
	ServerBackup *serverBackupHealthResponse `json:"server_backup,omitempty"`
}

// serverBackupHealthResponse is the server self-backup in the terms of the
// fleet health: health is "failing" when the last run failed, "stale" when
// it is overdue by the same automatic limit as a policy (twice the longest
// interval of its schedule), "idle" when it is off, "healthy" otherwise.
type serverBackupHealthResponse struct {
	Health          string  `json:"health"`
	Enabled         bool    `json:"enabled"`
	Overdue         bool    `json:"overdue"`
	LastStatus      string  `json:"last_status"`
	LastJobID       string  `json:"last_job_id"`
	LastSuccessAt   *string `json:"last_success_at"`
	StaleAfterHours int     `json:"stale_after_hours"`
}

// jobLink returns id, or "" for the nil UUID: a tick that could not start a
// job records its failure under it, and there is no job to open.
func jobLink(id string) string {
	if id == uuid.Nil.String() {
		return ""
	}
	return id
}

// serverBackupHealth returns the self-backup's fleet health for an admin
// session, nil for anyone else or when its status cannot be read.
func (h *DashboardHandler) serverBackupHealth(r *http.Request) *serverBackupHealthResponse {
	if h.selfBackup == nil || apiTokenFromCtx(r.Context()) != nil {
		return nil
	}
	if claims := claimsFromCtx(r.Context()); claims == nil || claims.Role != "admin" {
		return nil
	}
	st, err := h.selfBackup.Status(r.Context())
	if err != nil {
		h.logger.Warn("failed to read the self-backup status", zap.Error(err))
		return nil
	}
	health := "healthy"
	switch {
	case !st.Enabled:
		health = "idle"
	case st.Failing:
		health = "failing"
	case st.Overdue:
		health = "stale"
	}
	return &serverBackupHealthResponse{
		Health:          health,
		Enabled:         st.Enabled,
		Overdue:         st.Overdue,
		LastStatus:      st.LastStatus,
		LastJobID:       jobLink(st.LastJobID),
		LastSuccessAt:   rfc3339(st.LastSuccessAt),
		StaleAfterHours: st.StaleAfterHours,
	}
}

// destinationHealthResponse is one destination's maintenance: health is
// "stale" when its retention or check is overdue, "healthy" or "idle"
// otherwise. retention and check are null when not on schedule.
type destinationHealthResponse struct {
	DestinationID string                     `json:"destination_id"`
	Name          string                     `json:"name"`
	Health        string                     `json:"health"`
	AgentID       *string                    `json:"agent_id"` // runs its maintenance
	Retention     *maintenanceHealthResponse `json:"retention"`
	Check         *maintenanceHealthResponse `json:"check"`
}

type maintenanceHealthResponse struct {
	Overdue       bool    `json:"overdue"`
	LastSuccessAt *string `json:"last_success_at"`
	// StaleAfterHours is how long it may go without a success.
	StaleAfterHours int     `json:"stale_after_hours"`
	StaleSince      *string `json:"stale_since"` // when the alerts reported it overdue
}

// overdueMaintenanceResponse is an overdue retention sweep or integrity
// check of a destination the machine runs the maintenance of.
type overdueMaintenanceResponse struct {
	DestinationID string  `json:"destination_id"`
	Name          string  `json:"name"`
	Kind          string  `json:"kind"` // "retention" or "check"
	LastSuccessAt *string `json:"last_success_at"`
}

// machineHealthResponse is one agent: health is the worst of its enabled
// policies ("failing", "stale", "warning", "running", "healthy", "idle").
type machineHealthResponse struct {
	AgentID       string                   `json:"agent_id"`
	Name          string                   `json:"name"`
	Online        bool                     `json:"online"`
	LastSeenAt    *string                  `json:"last_seen_at"`
	Health        string                   `json:"health"`
	LastSuccessAt *string                  `json:"last_success_at"`
	Days          []dayJobActivityResponse `json:"days"` // backups per UTC day, oldest first
	Policies      []policyHealthResponse   `json:"policies"`
	// OverdueMaintenance makes the machine stale at least.
	OverdueMaintenance []overdueMaintenanceResponse `json:"overdue_maintenance"`
}

// policyHealthResponse is one policy, with the facts its health rests on.
type policyHealthResponse struct {
	PolicyID      string  `json:"policy_id"`
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	Health        string  `json:"health"`
	Running       bool    `json:"running"`
	RunningJobID  *string `json:"running_job_id"` // null when not running
	CreatedAt     string  `json:"created_at"`
	LastSuccessAt *string `json:"last_success_at"`
	// StaleAfterHours is how long it may go without a good backup, from its
	// schedule; 0 when not watched.
	StaleAfterHours     int                          `json:"stale_after_hours"`
	LastJob             *healthJobResponse           `json:"last_job"`
	FailingDestinations []failingDestinationResponse `json:"failing_destinations"`
	// Unusual is its newest unusual backup no admin has reviewed yet; null
	// when there is none.
	Unusual *unusualHealthResponse `json:"unusual"`
	// FailedRestoreTest is the destination whose last restore test failed, the
	// oldest first; null when there is none.
	FailedRestoreTest *failedRestoreTestResponse `json:"failed_restore_test"`
}

type failedRestoreTestResponse struct {
	DestinationID string  `json:"destination_id"`
	Name          string  `json:"name"`
	JobID         *string `json:"job_id"`
	At            *string `json:"at"`
}

type unusualHealthResponse struct {
	SnapshotID string `json:"snapshot_id"`
	CreatedAt  string `json:"created_at"`
	*unusual.Finding
}

type healthJobResponse struct {
	ID      string  `json:"id"`
	Status  string  `json:"status"`
	Partial bool    `json:"partial"`
	EndedAt *string `json:"ended_at"`
}

type failingDestinationResponse struct {
	DestinationID string `json:"destination_id"`
	Name          string `json:"name"`
	Since         string `json:"since"` // end of the first failed run since its last success
	Runs          int64  `json:"runs"`  // failed runs since then
}

// Health handles GET /api/v1/dashboard/health: per machine, whether its
// backups are in good shape and why not, worst first, with HealthDays days
// of outcomes for a sparkline. Read-only and open to every signed-in user,
// like the rest of the dashboard; an admin signed in with a session also gets
// the server's own backup (server_backup).
func (h *DashboardHandler) Health(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	health, err := h.repo.GetHealth(r.Context(), now, time.Local)
	if err != nil {
		h.logger.Error("failed to compute fleet health", zap.Error(err))
		ErrInternal(w)
		return
	}

	resp := fleetHealthResponse{
		GeneratedAt:  now.Format(time.RFC3339),
		Days:         repositories.HealthDays,
		Machines:     make([]machineHealthResponse, len(health.Machines)),
		Destinations: make([]destinationHealthResponse, len(health.Destinations)),
		ServerBackup: h.serverBackupHealth(r),
	}
	for i, d := range health.Destinations {
		dr := destinationHealthResponse{
			DestinationID: d.DestinationID.String(),
			Name:          d.Name,
			Health:        d.Health,
			Retention:     maintenanceResponse(d.Retention),
			Check:         maintenanceResponse(d.Check),
		}
		if d.AgentID != nil {
			id := d.AgentID.String()
			dr.AgentID = &id
		}
		resp.Destinations[i] = dr
	}
	for i, m := range health.Machines {
		days, _ := activityResponses(m.Days, nil)
		mr := machineHealthResponse{
			AgentID:            m.AgentID.String(),
			Name:               m.Name,
			Online:             m.Online,
			LastSeenAt:         rfc3339(m.LastSeenAt),
			Health:             m.Health,
			LastSuccessAt:      rfc3339(m.LastSuccessAt),
			Days:               days,
			Policies:           make([]policyHealthResponse, len(m.Policies)),
			OverdueMaintenance: make([]overdueMaintenanceResponse, len(m.OverdueMaintenance)),
		}
		for j, o := range m.OverdueMaintenance {
			mr.OverdueMaintenance[j] = overdueMaintenanceResponse{
				DestinationID: o.DestinationID.String(),
				Name:          o.Name,
				Kind:          o.Kind,
				LastSuccessAt: rfc3339(o.LastSuccessAt),
			}
		}
		for j, p := range m.Policies {
			pr := policyHealthResponse{
				PolicyID:            p.PolicyID.String(),
				Name:                p.Name,
				Enabled:             p.Enabled,
				Health:              p.Health,
				Running:             p.Running,
				CreatedAt:           p.CreatedAt.UTC().Format(time.RFC3339),
				LastSuccessAt:       rfc3339(p.LastSuccessAt),
				StaleAfterHours:     int(p.StaleLimit / time.Hour),
				FailingDestinations: make([]failingDestinationResponse, len(p.FailingDestinations)),
			}
			if p.RunningJobID != nil {
				id := p.RunningJobID.String()
				pr.RunningJobID = &id
			}
			if p.Unusual != nil {
				pr.Unusual = &unusualHealthResponse{
					SnapshotID: p.Unusual.ID.String(),
					CreatedAt:  p.Unusual.SnapshotAt.UTC().Format(time.RFC3339),
					Finding:    unusual.Parse(p.Unusual.Finding),
				}
			}
			if f := p.FailedRestoreTest; f != nil {
				pr.FailedRestoreTest = &failedRestoreTestResponse{
					DestinationID: f.DestinationID.String(), Name: f.Name, At: rfc3339(f.At),
				}
				if f.JobID != nil {
					id := f.JobID.String()
					pr.FailedRestoreTest.JobID = &id
				}
			}
			if p.LastJob != nil {
				pr.LastJob = &healthJobResponse{
					ID:      p.LastJob.ID.String(),
					Status:  p.LastJob.Status,
					Partial: p.LastJob.Partial,
					EndedAt: rfc3339(p.LastJob.EndedAt),
				}
			}
			for k, f := range p.FailingDestinations {
				pr.FailingDestinations[k] = failingDestinationResponse{
					DestinationID: f.DestinationID.String(),
					Name:          f.Name,
					Since:         f.Since.UTC().Format(time.RFC3339),
					Runs:          f.Runs,
				}
			}
			mr.Policies[j] = pr
		}
		resp.Machines[i] = mr
	}
	Ok(w, resp)
}

// maintenanceResponse renders a destination's retention or check health,
// nil staying nil.
func maintenanceResponse(m *repositories.MaintenanceHealth) *maintenanceHealthResponse {
	if m == nil {
		return nil
	}
	return &maintenanceHealthResponse{
		Overdue:         m.Overdue,
		LastSuccessAt:   rfc3339(m.LastSuccessAt),
		StaleAfterHours: int(m.StaleLimit / time.Hour),
		StaleSince:      rfc3339(m.StaleSince),
	}
}

// rfc3339 formats an optional time in UTC, nil staying nil.
func rfc3339(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// calendarDayResponse is one UTC day of the backup calendar. Partial is part
// of Failed; Missed counts policies whose schedule fired without a backup.
type calendarDayResponse struct {
	Date      string `json:"date"`
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
	Partial   int64  `json:"partial"`
	Running   int64  `json:"running"`
	Missed    int64  `json:"missed"`
	Bytes     int64  `json:"bytes"`
}

// calendarResponse is the payload of GET /api/v1/dashboard/calendar.
type calendarResponse struct {
	Days  int                   `json:"days"`
	Since *string               `json:"since"` // when the scope began, RFC 3339
	Items []calendarDayResponse `json:"items"` // oldest first, the last one today
}

// Calendar handles GET /api/v1/dashboard/calendar?days=N and at most one of
// agent_id, policy_id or destination_id: backups per UTC day over the last N
// days (default 365, at most repositories.MaxCalendarDays) for the fleet or
// that object, with the scheduled runs that never happened. Read-only and
// open to every signed-in user, like the rest of the dashboard.
func (h *DashboardHandler) Calendar(w http.ResponseWriter, r *http.Request) {
	days := 365
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > repositories.MaxCalendarDays {
			ErrBadRequest(w, fmt.Sprintf("days must be a whole number from 1 to %d", repositories.MaxCalendarDays))
			return
		}
		days = n
	}

	var scope repositories.CalendarScope
	set := 0
	for _, f := range []struct {
		param string
		dst   **uuid.UUID
	}{
		{"agent_id", &scope.AgentID},
		{"policy_id", &scope.PolicyID},
		{"destination_id", &scope.DestinationID},
	} {
		v := r.URL.Query().Get(f.param)
		if v == "" {
			continue
		}
		id, err := parseUUIDString(v)
		if err != nil {
			ErrBadRequest(w, "invalid "+f.param+": must be a valid UUID")
			return
		}
		*f.dst = &id
		set++
	}
	if set > 1 {
		ErrBadRequest(w, "give at most one of agent_id, policy_id and destination_id")
		return
	}

	cal, err := h.repo.GetCalendar(r.Context(), scope, days, time.Now().UTC(), time.Local)
	if errors.Is(err, repositories.ErrNotFound) {
		ErrNotFound(w)
		return
	}
	if err != nil {
		h.logger.Error("failed to compute backup calendar", zap.Error(err))
		ErrInternal(w)
		return
	}

	resp := calendarResponse{Days: days, Since: rfc3339(cal.Since), Items: make([]calendarDayResponse, len(cal.Days))}
	for i, d := range cal.Days {
		resp.Items[i] = calendarDayResponse{
			Date: d.Date, Succeeded: d.Succeeded, Failed: d.Failed, Partial: d.Partial,
			Running: d.Running, Missed: d.Missed, Bytes: d.Bytes,
		}
	}
	Ok(w, resp)
}
