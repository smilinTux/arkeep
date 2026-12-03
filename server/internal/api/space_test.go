package api

import (
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// createSpaceSnapshot stores a snapshot with a restic summary.
func createSpaceSnapshot(t *testing.T, deps *testDeps, policyID *uuid.UUID, destID uuid.UUID, at time.Time, logical, added, packed int64) {
	t.Helper()
	end := at.Add(time.Minute)
	s := &db.Snapshot{
		PolicyID: policyID, DestinationID: destID, SnapshotID: uuid.NewString(),
		SizeBytes: packed, SnapshotAt: at,
		SnapshotSummary: db.SnapshotSummary{BackupStart: &at, BackupEnd: &end, TotalBytesProcessed: logical, DataAdded: added},
	}
	if err := deps.snaps.Create(context.Background(), s); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
}

type spaceShare struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	SnapshotCount      int    `json:"snapshot_count"`
	DataAddedPacked    int64  `json:"data_added_packed"`
	LatestLogicalBytes int64  `json:"latest_logical_bytes"`
}

type spaceGrowth struct {
	Method      string  `json:"method"`
	BytesPerDay float64 `json:"bytes_per_day"`
	BasisDays   float64 `json:"basis_days"`
}

// TestSpaceHandler_Destination checks the figures of a destination: totals
// and ratios over its snapshots, its size history and the growth fitted
// through it, and its split by policy.
func TestSpaceHandler_Destination(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	agent := createDBAgent(t, e.deps, "web-01")
	web := createDBPolicy(t, e.deps, "Web files", agent.ID)
	dbp := createDBPolicy(t, e.deps, "Database", agent.ID)
	dest := createDBDestination(t, e.deps, "Primary NAS", "local")
	other := createDBDestination(t, e.deps, "Offsite", "local")
	now := time.Now().UTC()

	createSpaceSnapshot(t, e.deps, &web.ID, dest.ID, now.Add(-10*24*time.Hour), 4000, 3000, 1000)
	createSpaceSnapshot(t, e.deps, &web.ID, dest.ID, now.Add(-time.Hour), 4400, 600, 200)
	createSpaceSnapshot(t, e.deps, &dbp.ID, dest.ID, now.Add(-2*time.Hour), 1600, 400, 300)
	createSpaceSnapshot(t, e.deps, &web.ID, other.ID, now, 9999, 9999, 9999) // another destination
	for i, size := range []int64{1000, 1250, 1500} {
		at := now.Add(time.Duration(i*5-10) * 24 * time.Hour)
		if err := e.deps.dests.UpdateRepoSize(ctx, dest.ID, size, at); err != nil {
			t.Fatal(err)
		}
	}

	resp := e.get(t, "/api/v1/destinations/"+dest.ID.String()+"/space?days=30", e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var got struct {
		StoredBytes      int64       `json:"stored_bytes"`
		StoredUpdatedAt  string      `json:"stored_updated_at"`
		SnapshotCount    int         `json:"snapshot_count"`
		SummaryCount     int         `json:"summary_count"`
		LogicalBytes     int64       `json:"logical_bytes"`
		DataAdded        int64       `json:"data_added"`
		DataAddedPacked  int64       `json:"data_added_packed"`
		DedupRatio       float64     `json:"dedup_ratio"`
		CompressionRatio float64     `json:"compression_ratio"`
		Growth           spaceGrowth `json:"growth"`
		SizeHistory      []struct {
			SizeBytes int64 `json:"size_bytes"`
		} `json:"size_history"`
		AddedByDay []struct {
			Day             string `json:"day"`
			DataAddedPacked int64  `json:"data_added_packed"`
		} `json:"added_by_day"`
		Policies   []spaceShare `json:"policies"`
		WindowDays int          `json:"window_days"`
	}
	decodeData(t, resp, &got)

	if got.StoredBytes != 1500 || got.StoredUpdatedAt == "" {
		t.Errorf("stored = %d at %q", got.StoredBytes, got.StoredUpdatedAt)
	}
	if got.SnapshotCount != 3 || got.SummaryCount != 3 || got.LogicalBytes != 10000 || got.DataAdded != 4000 || got.DataAddedPacked != 1500 {
		t.Errorf("totals = %+v", got)
	}
	if got.DedupRatio != 10000.0/1500 || got.CompressionRatio != 4000.0/1500 {
		t.Errorf("ratios = %v dedup, %v compression", got.DedupRatio, got.CompressionRatio)
	}
	if got.Growth.Method != "history" || math.Abs(got.Growth.BytesPerDay-50) > 1e-6 || got.Growth.BasisDays != 10 {
		t.Errorf("growth = %+v, want 50 B a day over 10 days from history", got.Growth)
	}
	if len(got.SizeHistory) != 3 || got.SizeHistory[2].SizeBytes != 1500 {
		t.Errorf("size history = %+v", got.SizeHistory)
	}
	if got.WindowDays != 30 || len(got.AddedByDay) != 31 {
		t.Errorf("window = %d days, %d day entries", got.WindowDays, len(got.AddedByDay))
	}
	if last := got.AddedByDay[len(got.AddedByDay)-1]; last.Day != now.Format(time.DateOnly) {
		t.Errorf("last day = %+v", last)
	}
	if len(got.Policies) != 2 || got.Policies[0].Name != "Web files" || got.Policies[0].DataAddedPacked != 1200 ||
		got.Policies[0].LatestLogicalBytes != 4400 || got.Policies[1].ID != dbp.ID.String() {
		t.Errorf("policies = %+v", got.Policies)
	}
}

// TestSpaceHandler_DestinationWithoutHistory falls back to the data the
// backups added when there is no size history to fit.
func TestSpaceHandler_DestinationWithoutHistory(t *testing.T) {
	e := newTestEnv(t)
	dest := createDBDestination(t, e.deps, "USB", "local")
	now := time.Now().UTC()
	createSpaceSnapshot(t, e.deps, nil, dest.ID, now.Add(-4*24*time.Hour), 100, 80, 40)
	createSpaceSnapshot(t, e.deps, nil, dest.ID, now.Add(-2*24*time.Hour), 100, 80, 40)

	resp := e.get(t, "/api/v1/destinations/"+dest.ID.String()+"/space", e.adminToken(t))
	assertStatus(t, resp, http.StatusOK)
	var got struct {
		StoredUpdatedAt string       `json:"stored_updated_at"`
		DedupRatio      float64      `json:"dedup_ratio"`
		Growth          *spaceGrowth `json:"growth"`
		Policies        []spaceShare `json:"policies"`
		WindowDays      int          `json:"window_days"`
	}
	decodeData(t, resp, &got)
	if got.StoredUpdatedAt != "" || got.DedupRatio != 0 {
		t.Errorf("unmeasured repository: updated %q, dedup %v", got.StoredUpdatedAt, got.DedupRatio)
	}
	if got.Growth == nil || got.Growth.Method != "backups" || math.Abs(got.Growth.BytesPerDay-20) > 0.01 {
		t.Errorf("growth = %+v, want 20 B a day from backups", got.Growth)
	}
	if len(got.Policies) != 1 || got.Policies[0].ID != "" || got.Policies[0].SnapshotCount != 2 {
		t.Errorf("imported snapshots share = %+v", got.Policies)
	}
	if got.WindowDays != spaceDefaultDays {
		t.Errorf("window = %d", got.WindowDays)
	}
}

// TestSpaceHandler_Policy checks the figures of a policy across its
// destinations and the list of its backups.
func TestSpaceHandler_Policy(t *testing.T) {
	e := newTestEnv(t)
	agent := createDBAgent(t, e.deps, "db-01")
	p := createDBPolicy(t, e.deps, "Postgres dumps", agent.ID)
	nas := createDBDestination(t, e.deps, "NAS", "local")
	usb := createDBDestination(t, e.deps, "USB", "local")
	now := time.Now().UTC()
	createSpaceSnapshot(t, e.deps, &p.ID, nas.ID, now.Add(-200*24*time.Hour), 1000, 900, 450) // outside the window
	createSpaceSnapshot(t, e.deps, &p.ID, nas.ID, now.Add(-3*24*time.Hour), 1000, 100, 50)
	createSpaceSnapshot(t, e.deps, &p.ID, usb.ID, now.Add(-3*24*time.Hour), 1000, 900, 400)
	createSpaceSnapshot(t, e.deps, &p.ID, nas.ID, now.Add(-time.Hour), 1100, 100, 50)

	resp := e.get(t, "/api/v1/policies/"+p.ID.String()+"/space", e.userToken(t))
	assertStatus(t, resp, http.StatusOK)
	var got struct {
		SnapshotCount   int          `json:"snapshot_count"`
		LogicalBytes    int64        `json:"logical_bytes"`
		DataAddedPacked int64        `json:"data_added_packed"`
		DedupRatio      float64      `json:"dedup_ratio"`
		Growth          *spaceGrowth `json:"growth"`
		Backups         []struct {
			DestinationName string `json:"destination_name"`
			DataAddedPacked int64  `json:"data_added_packed"`
		} `json:"backups"`
		Destinations []spaceShare `json:"destinations"`
	}
	decodeData(t, resp, &got)
	if got.SnapshotCount != 4 || got.LogicalBytes != 4100 || got.DataAddedPacked != 950 || got.DedupRatio != 4100.0/950 {
		t.Errorf("totals = %+v", got)
	}
	if len(got.Backups) != 3 || got.Backups[2].DestinationName != "NAS" || got.Backups[2].DataAddedPacked != 50 {
		t.Errorf("backups = %+v", got.Backups)
	}
	if got.Growth == nil || got.Growth.Method != "backups" || math.Abs(got.Growth.BytesPerDay-500.0/3) > 0.5 {
		t.Errorf("growth = %+v, want about 167 B a day", got.Growth)
	}
	if len(got.Destinations) != 2 || got.Destinations[0].Name != "NAS" || got.Destinations[0].DataAddedPacked != 550 || got.Destinations[0].LatestLogicalBytes != 1100 {
		t.Errorf("destinations = %+v", got.Destinations)
	}
}

func TestSpaceHandler_NotFound(t *testing.T) {
	e := newTestEnv(t)
	for _, path := range []string{"/api/v1/destinations/", "/api/v1/policies/"} {
		resp := e.get(t, path+uuid.NewString()+"/space", e.adminToken(t))
		assertStatus(t, resp, http.StatusNotFound)
		resp = e.get(t, path+"not-a-uuid/space", e.adminToken(t))
		assertStatus(t, resp, http.StatusBadRequest)
	}
}

func TestWindowDays(t *testing.T) {
	for raw, want := range map[string]int{"": spaceDefaultDays, "abc": spaceDefaultDays, "-3": spaceDefaultDays, "7": 7, "99999": spaceMaxDays} {
		r, _ := http.NewRequest(http.MethodGet, "/x?days="+raw, nil)
		if got := windowDays(r); got != want {
			t.Errorf("windowDays(%q) = %d, want %d", raw, got, want)
		}
	}
}
