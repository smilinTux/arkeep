// Package space computes the storage figures of a destination or a policy:
// how much the snapshots would take restored (logical size), how much they
// added to the repository before and after compression, the deduplication and
// compression ratios that follow, and how fast the stored size grows.
//
// Every figure comes from data the server already has: the restic summary of
// each snapshot (total_bytes_processed, data_added, data_added_packed) and the
// repository size (restic stats --mode raw-data) the agent reports after each
// backup, kept over time as size samples. Nothing here runs restic.
package space

import (
	"cmp"
	"slices"
	"time"
)

// Snapshot is what the figures need of one live snapshot.
type Snapshot struct {
	// PolicyID is empty for a snapshot imported from an existing repository.
	PolicyID        string
	PolicyName      string
	DestinationID   string
	DestinationName string
	At              time.Time
	// LogicalBytes is restic's total_bytes_processed: the size of the files the
	// backup read, which is what restoring the snapshot would write.
	LogicalBytes int64
	// DataAdded and DataAddedPacked are what the snapshot added to the
	// repository after deduplication, before and after compression.
	DataAdded       int64
	DataAddedPacked int64
	// HasSummary is false when restic recorded no summary for the snapshot
	// (restic < 0.17, or a record not synced since the summary was added): its
	// sizes are then unknown, not zero.
	HasSummary bool
}

// Sample is the stored size of a repository at a point in time.
type Sample struct {
	At        time.Time `json:"at"`
	SizeBytes int64     `json:"size_bytes"`
}

// Totals sums the sizes of a set of snapshots.
type Totals struct {
	SnapshotCount int `json:"snapshot_count"`
	// SummaryCount is how many of them have a restic summary, so a reader can
	// tell figures over every snapshot from figures over some.
	SummaryCount    int   `json:"summary_count"`
	LogicalBytes    int64 `json:"logical_bytes"`
	DataAdded       int64 `json:"data_added"`
	DataAddedPacked int64 `json:"data_added_packed"`
}

// Total sums snaps.
func Total(snaps []Snapshot) Totals {
	var t Totals
	for _, s := range snaps {
		t.SnapshotCount++
		if !s.HasSummary {
			continue
		}
		t.SummaryCount++
		t.LogicalBytes += s.LogicalBytes
		t.DataAdded += s.DataAdded
		t.DataAddedPacked += s.DataAddedPacked
	}
	return t
}

// Ratio returns num/den, or 0 when either is not positive, meaning unknown.
func Ratio(num, den int64) float64 {
	if num <= 0 || den <= 0 {
		return 0
	}
	return float64(num) / float64(den)
}

// Growth is how fast stored data grows.
type Growth struct {
	// Method is "history" for a fit through the repository's size samples, or
	// "backups" for the data the backups added, when there is no history
	// long enough. Only "history" sees what pruning removes.
	Method      string  `json:"method"`
	BytesPerDay float64 `json:"bytes_per_day"`
	// BasisDays is the length of the period the rate was measured over.
	BasisDays float64 `json:"basis_days"`
}

// MinBasis is the shortest period a growth rate is measured over. A rate
// from a few hours of data says more about the time of day than the trend.
const MinBasis = 24 * time.Hour

const day = 24 * time.Hour

// GrowthFromSamples fits a least squares line through samples (in time
// order) and returns its slope. It returns nil when the samples span less
// than MinBasis.
func GrowthFromSamples(samples []Sample) *Growth {
	if len(samples) < 2 {
		return nil
	}
	first, last := samples[0].At, samples[len(samples)-1].At
	if last.Sub(first) < MinBasis {
		return nil
	}
	n := float64(len(samples))
	var sx, sy float64
	for _, s := range samples {
		sx += s.At.Sub(first).Hours() / 24
		sy += float64(s.SizeBytes)
	}
	mx, my := sx/n, sy/n
	var cov, vx float64
	for _, s := range samples {
		dx := s.At.Sub(first).Hours()/24 - mx
		cov += dx * (float64(s.SizeBytes) - my)
		vx += dx * dx
	}
	if vx == 0 {
		return nil
	}
	return &Growth{Method: "history", BytesPerDay: cov / vx, BasisDays: last.Sub(first).Hours() / 24}
}

// GrowthFromBackups returns the stored data added per day by the snapshots
// taken in [since, now], measured from the first of them to now. It returns
// nil when they span less than MinBasis or have no summary.
func GrowthFromBackups(snaps []Snapshot, since, now time.Time) *Growth {
	var first time.Time
	var added int64
	found := false
	for _, s := range snaps {
		if s.At.Before(since) || s.At.After(now) || !s.HasSummary {
			continue
		}
		if !found || s.At.Before(first) {
			first = s.At
		}
		found = true
		added += s.DataAddedPacked
	}
	if !found || now.Sub(first) < MinBasis {
		return nil
	}
	days := now.Sub(first).Hours() / 24
	return &Growth{Method: "backups", BytesPerDay: float64(added) / days, BasisDays: days}
}

// Day sums the snapshots taken on one UTC day.
type Day struct {
	Day             string `json:"day"` // YYYY-MM-DD
	Snapshots       int    `json:"snapshots"`
	LogicalBytes    int64  `json:"logical_bytes"`
	DataAdded       int64  `json:"data_added"`
	DataAddedPacked int64  `json:"data_added_packed"`
}

// ByDay sums snaps per UTC day from since to now, with a zero entry for each
// day without snapshots so a chart shows the gaps.
func ByDay(snaps []Snapshot, since, now time.Time) []Day {
	start := since.UTC().Truncate(day)
	end := now.UTC().Truncate(day)
	if end.Before(start) {
		return []Day{}
	}
	days := make([]Day, int(end.Sub(start)/day)+1)
	for i := range days {
		days[i].Day = start.Add(time.Duration(i) * day).Format(time.DateOnly)
	}
	for _, s := range snaps {
		at := s.At.UTC()
		if at.Before(start) || at.After(now) {
			continue
		}
		d := &days[int(at.Truncate(day).Sub(start)/day)]
		d.Snapshots++
		if s.HasSummary {
			d.LogicalBytes += s.LogicalBytes
			d.DataAdded += s.DataAdded
			d.DataAddedPacked += s.DataAddedPacked
		}
	}
	return days
}

// Share is one policy's part of a destination, or one destination's part
// of a policy.
type Share struct {
	ID              string `json:"id"` // empty for imported snapshots
	Name            string `json:"name"`
	SnapshotCount   int    `json:"snapshot_count"`
	LogicalBytes    int64  `json:"logical_bytes"`
	DataAdded       int64  `json:"data_added"`
	DataAddedPacked int64  `json:"data_added_packed"`
	// LatestLogicalBytes is the logical size of the newest snapshot with a
	// summary: the current size of what is being backed up.
	LatestLogicalBytes int64     `json:"latest_logical_bytes"`
	LatestAt           time.Time `json:"latest_at"`
}

// ByPolicy splits snaps by policy.
func ByPolicy(snaps []Snapshot) []Share {
	return split(snaps, func(s Snapshot) (string, string) { return s.PolicyID, s.PolicyName })
}

// ByDestination splits snaps by destination.
func ByDestination(snaps []Snapshot) []Share {
	return split(snaps, func(s Snapshot) (string, string) { return s.DestinationID, s.DestinationName })
}

// split groups snaps by key, largest stored share first.
func split(snaps []Snapshot, key func(Snapshot) (string, string)) []Share {
	index := map[string]int{}
	shares := []Share{}
	for _, s := range snaps {
		id, name := key(s)
		i, ok := index[id]
		if !ok {
			i = len(shares)
			index[id] = i
			shares = append(shares, Share{ID: id, Name: name})
		}
		sh := &shares[i]
		sh.SnapshotCount++
		if !s.HasSummary {
			continue
		}
		sh.LogicalBytes += s.LogicalBytes
		sh.DataAdded += s.DataAdded
		sh.DataAddedPacked += s.DataAddedPacked
		if !s.At.Before(sh.LatestAt) {
			sh.LatestAt = s.At
			sh.LatestLogicalBytes = s.LogicalBytes
		}
	}
	slices.SortStableFunc(shares, func(a, b Share) int {
		return cmp.Or(cmp.Compare(b.DataAddedPacked, a.DataAddedPacked), cmp.Compare(a.Name, b.Name))
	})
	return shares
}
