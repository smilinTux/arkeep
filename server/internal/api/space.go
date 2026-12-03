package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/space"
)

// Window of the space history: GET .../space?days=N, default and limits.
const (
	spaceDefaultDays = 90
	spaceMaxDays     = 730
	// spaceMaxBackups caps the backups listed for a policy, newest kept.
	spaceMaxBackups = 200
)

// SpaceHandler serves the storage figures of destinations and policies.
type SpaceHandler struct {
	space        repositories.SpaceRepository
	destinations repositories.DestinationRepository
	policies     repositories.PolicyRepository
	logger       *zap.Logger
	now          func() time.Time
}

// NewSpaceHandler creates a new SpaceHandler.
func NewSpaceHandler(spaceRepo repositories.SpaceRepository, destinations repositories.DestinationRepository, policies repositories.PolicyRepository, logger *zap.Logger) *SpaceHandler {
	return &SpaceHandler{space: spaceRepo, destinations: destinations, policies: policies, logger: logger.Named("space"), now: time.Now}
}

// destinationSpaceResponse is the body of GET /destinations/{id}/space.
type destinationSpaceResponse struct {
	// StoredBytes is the repository's size on disk (restic raw-data), as of
	// StoredUpdatedAt ("" when never measured).
	StoredBytes     int64  `json:"stored_bytes"`
	StoredUpdatedAt string `json:"stored_updated_at"`
	space.Totals
	// DedupRatio is the logical size of every snapshot over StoredBytes: how
	// many times larger a restore of every snapshot would be than what is
	// stored. 0 when unknown.
	DedupRatio float64 `json:"dedup_ratio"`
	// CompressionRatio is data_added over data_added_packed of the snapshots:
	// how much compression shrank what they added. 0 when unknown.
	CompressionRatio float64        `json:"compression_ratio"`
	Growth           *space.Growth  `json:"growth"`
	SizeHistory      []space.Sample `json:"size_history"`
	AddedByDay       []space.Day    `json:"added_by_day"`
	Policies         []space.Share  `json:"policies"`
	WindowDays       int            `json:"window_days"`
}

// policySpaceResponse is the body of GET /policies/{id}/space.
type policySpaceResponse struct {
	space.Totals
	// DedupRatio is the logical size of the policy's snapshots over what they
	// added to their repositories after compression. 0 when unknown.
	DedupRatio       float64       `json:"dedup_ratio"`
	CompressionRatio float64       `json:"compression_ratio"`
	Growth           *space.Growth `json:"growth"`
	// Backups are the policy's snapshots in the window, oldest first.
	Backups      []backupSpace `json:"backups"`
	AddedByDay   []space.Day   `json:"added_by_day"`
	Destinations []space.Share `json:"destinations"`
	WindowDays   int           `json:"window_days"`
}

// backupSpace is what one backup of a policy wrote to one destination.
type backupSpace struct {
	At              time.Time `json:"at"`
	DestinationID   string    `json:"destination_id"`
	DestinationName string    `json:"destination_name"`
	LogicalBytes    int64     `json:"logical_bytes"`
	DataAdded       int64     `json:"data_added"`
	DataAddedPacked int64     `json:"data_added_packed"`
	HasSummary      bool      `json:"has_summary"`
}

// windowDays reads ?days=, falling back to the default when it is missing or
// not a positive number, and capping it.
func windowDays(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || n <= 0 {
		return spaceDefaultDays
	}
	return min(n, spaceMaxDays)
}

// Destination handles GET /api/v1/destinations/{id}/space.
func (h *SpaceHandler) Destination(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	dest, err := h.destinations.GetByID(r.Context(), id)
	if err != nil {
		h.fail(w, err, "destination", id.String())
		return
	}
	snaps, err := h.space.SnapshotsByDestination(r.Context(), id)
	if err != nil {
		h.fail(w, err, "destination", id.String())
		return
	}
	days := windowDays(r)
	now := h.now().UTC()
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	history, err := h.space.SizeHistory(r.Context(), id, since)
	if err != nil {
		h.fail(w, err, "destination", id.String())
		return
	}

	totals := space.Total(snaps)
	resp := destinationSpaceResponse{
		StoredBytes:      dest.RepoSizeBytes,
		Totals:           totals,
		DedupRatio:       space.Ratio(totals.LogicalBytes, dest.RepoSizeBytes),
		CompressionRatio: space.Ratio(totals.DataAdded, totals.DataAddedPacked),
		Growth:           space.GrowthFromSamples(history),
		SizeHistory:      history,
		AddedByDay:       space.ByDay(snaps, since, now),
		Policies:         space.ByPolicy(snaps),
		WindowDays:       days,
	}
	if dest.RepoSizeUpdatedAt != nil {
		resp.StoredUpdatedAt = dest.RepoSizeUpdatedAt.UTC().Format(time.RFC3339)
	}
	if resp.Growth == nil {
		resp.Growth = space.GrowthFromBackups(snaps, since, now)
	}
	Ok(w, resp)
}

// Policy handles GET /api/v1/policies/{id}/space.
func (h *SpaceHandler) Policy(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUUID(w, r, "id")
	if !ok {
		return
	}
	if _, err := h.policies.GetByID(r.Context(), id); err != nil {
		h.fail(w, err, "policy", id.String())
		return
	}
	snaps, err := h.space.SnapshotsByPolicy(r.Context(), id)
	if err != nil {
		h.fail(w, err, "policy", id.String())
		return
	}
	days := windowDays(r)
	now := h.now().UTC()
	since := now.Add(-time.Duration(days) * 24 * time.Hour)

	totals := space.Total(snaps)
	resp := policySpaceResponse{
		Totals:           totals,
		DedupRatio:       space.Ratio(totals.LogicalBytes, totals.DataAddedPacked),
		CompressionRatio: space.Ratio(totals.DataAdded, totals.DataAddedPacked),
		Growth:           space.GrowthFromBackups(snaps, since, now),
		Backups:          []backupSpace{},
		AddedByDay:       space.ByDay(snaps, since, now),
		Destinations:     space.ByDestination(snaps),
		WindowDays:       days,
	}
	for _, s := range snaps {
		if s.At.Before(since) {
			continue
		}
		resp.Backups = append(resp.Backups, backupSpace{
			At: s.At, DestinationID: s.DestinationID, DestinationName: s.DestinationName,
			LogicalBytes: s.LogicalBytes, DataAdded: s.DataAdded, DataAddedPacked: s.DataAddedPacked,
			HasSummary: s.HasSummary,
		})
	}
	if n := len(resp.Backups); n > spaceMaxBackups {
		resp.Backups = resp.Backups[n-spaceMaxBackups:]
	}
	Ok(w, resp)
}

func (h *SpaceHandler) fail(w http.ResponseWriter, err error, kind, id string) {
	if errors.Is(err, repositories.ErrNotFound) {
		ErrNotFound(w)
		return
	}
	h.logger.Error("failed to read space figures", zap.String(kind, id), zap.Error(err))
	ErrInternal(w)
}
