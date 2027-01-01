package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// DashboardHandler serves the aggregated statistics endpoint used by the
// dashboard page. It delegates the computation to DashboardRepository, except
// for the restore tests: whether one is overdue depends on its cron schedule.
type DashboardHandler struct {
	repo     repositories.DashboardRepository
	policies repositories.PolicyRepository
	logger   *zap.Logger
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
type dayJobActivityResponse struct {
	Date      string `json:"date"` // "YYYY-MM-DD"
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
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

	jobActivity := make([]dayJobActivityResponse, len(stats.JobActivity))
	for i, d := range stats.JobActivity {
		jobActivity[i] = dayJobActivityResponse{
			Date:      d.Date,
			Succeeded: d.Succeeded,
			Failed:    d.Failed,
		}
	}

	sizeActivity := make([]daySizeActivityResponse, len(stats.SizeActivity))
	for i, d := range stats.SizeActivity {
		sizeActivity[i] = daySizeActivityResponse{
			Date:      d.Date,
			SizeBytes: d.SizeBytes,
		}
	}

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
