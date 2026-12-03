package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// DashboardHandler serves the aggregated statistics endpoint used by the
// dashboard page. It delegates all computation to DashboardRepository so
// the handler itself remains a thin HTTP adapter with no business logic.
type DashboardHandler struct {
	repo   repositories.DashboardRepository
	logger *zap.Logger
}

// NewDashboardHandler creates a new DashboardHandler.
func NewDashboardHandler(repo repositories.DashboardRepository, logger *zap.Logger) *DashboardHandler {
	return &DashboardHandler{
		repo:   repo,
		logger: logger.Named("dashboard_handler"),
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

	// 7-day activity arrays (index 0 = 6 days ago, index 6 = today)
	JobActivity  []dayJobActivityResponse  `json:"job_activity"`
	SizeActivity []daySizeActivityResponse `json:"size_activity"`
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
		JobActivity:        jobActivity,
		SizeActivity:       sizeActivity,
	})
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
}

// policyHealthResponse is one policy, with the facts its health rests on.
type policyHealthResponse struct {
	PolicyID      string  `json:"policy_id"`
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	Health        string  `json:"health"`
	Running       bool    `json:"running"`
	CreatedAt     string  `json:"created_at"`
	LastSuccessAt *string `json:"last_success_at"`
	// StaleAfterHours is how long it may go without a good backup, from its
	// schedule; 0 when not watched.
	StaleAfterHours     int                          `json:"stale_after_hours"`
	LastJob             *healthJobResponse           `json:"last_job"`
	FailingDestinations []failingDestinationResponse `json:"failing_destinations"`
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
// like the rest of the dashboard.
func (h *DashboardHandler) Health(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	health, err := h.repo.GetHealth(r.Context(), now, time.Local)
	if err != nil {
		h.logger.Error("failed to compute fleet health", zap.Error(err))
		ErrInternal(w)
		return
	}

	resp := fleetHealthResponse{
		GeneratedAt: now.Format(time.RFC3339),
		Days:        repositories.HealthDays,
		Machines:    make([]machineHealthResponse, len(health.Machines)),
	}
	for i, m := range health.Machines {
		days, _ := activityResponses(m.Days, nil)
		mr := machineHealthResponse{
			AgentID:       m.AgentID.String(),
			Name:          m.Name,
			Online:        m.Online,
			LastSeenAt:    rfc3339(m.LastSeenAt),
			Health:        m.Health,
			LastSuccessAt: rfc3339(m.LastSuccessAt),
			Days:          days,
			Policies:      make([]policyHealthResponse, len(m.Policies)),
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

// rfc3339 formats an optional time in UTC, nil staying nil.
func rfc3339(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}
