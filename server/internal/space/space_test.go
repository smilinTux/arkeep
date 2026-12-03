package space

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC)

func snap(policy, dest string, at time.Time, logical, added, packed int64) Snapshot {
	return Snapshot{PolicyID: policy, PolicyName: "policy " + policy, DestinationID: dest, DestinationName: "dest " + dest,
		At: at, LogicalBytes: logical, DataAdded: added, DataAddedPacked: packed, HasSummary: true}
}

func TestTotal_SkipsSnapshotsWithoutSummary(t *testing.T) {
	snaps := []Snapshot{
		snap("p", "d", t0, 1000, 400, 200),
		snap("p", "d", t0.Add(day), 1000, 50, 20),
		{PolicyID: "p", DestinationID: "d", At: t0.Add(2 * day)}, // no summary
	}
	got := Total(snaps)
	want := Totals{SnapshotCount: 3, SummaryCount: 2, LogicalBytes: 2000, DataAdded: 450, DataAddedPacked: 220}
	if got != want {
		t.Errorf("Total = %+v, want %+v", got, want)
	}
}

func TestRatio(t *testing.T) {
	for _, c := range []struct {
		num, den int64
		want     float64
	}{{2000, 500, 4}, {0, 500, 0}, {500, 0, 0}, {-1, 5, 0}} {
		if got := Ratio(c.num, c.den); got != c.want {
			t.Errorf("Ratio(%d, %d) = %v, want %v", c.num, c.den, got, c.want)
		}
	}
}

func TestGrowthFromSamples_FitsALine(t *testing.T) {
	// 1 GB plus 10 MB a day, with noise that cancels out.
	var samples []Sample
	for i := range 11 {
		noise := int64(0)
		if i%2 == 1 {
			noise = 1_000_000
		} else if i > 0 {
			noise = -1_000_000
		}
		samples = append(samples, Sample{At: t0.Add(time.Duration(i) * day), SizeBytes: 1_000_000_000 + int64(i)*10_000_000 + noise})
	}
	g := GrowthFromSamples(samples)
	if g == nil {
		t.Fatal("no growth")
	}
	if g.Method != "history" || g.BasisDays != 10 {
		t.Errorf("growth = %+v", g)
	}
	if math.Abs(g.BytesPerDay-10_000_000) > 300_000 {
		t.Errorf("BytesPerDay = %v, want about 10 MB", g.BytesPerDay)
	}
}

func TestGrowthFromSamples_SeesPruning(t *testing.T) {
	g := GrowthFromSamples([]Sample{{t0, 2000}, {t0.Add(day), 1500}, {t0.Add(2 * day), 1000}})
	if g == nil || g.BytesPerDay != -500 {
		t.Errorf("growth = %+v, want -500 a day", g)
	}
}

func TestGrowthFromSamples_NeedsADay(t *testing.T) {
	if g := GrowthFromSamples([]Sample{{t0, 1}, {t0.Add(23 * time.Hour), 2}}); g != nil {
		t.Errorf("growth from 23 h = %+v, want nil", g)
	}
	if g := GrowthFromSamples([]Sample{{t0, 1}}); g != nil {
		t.Errorf("growth from one sample = %+v, want nil", g)
	}
}

func TestGrowthFromBackups(t *testing.T) {
	snaps := []Snapshot{
		snap("p", "d", t0.Add(-10*day), 1000, 9999, 9999), // before the window
		snap("p", "d", t0, 1000, 400, 300),
		snap("p", "d", t0.Add(day), 1000, 100, 100),
		{At: t0.Add(day)}, // no summary
	}
	g := GrowthFromBackups(snaps, t0.Add(-time.Hour), t0.Add(4*day))
	if g == nil {
		t.Fatal("no growth")
	}
	if g.Method != "backups" || g.BasisDays != 4 || g.BytesPerDay != 100 {
		t.Errorf("growth = %+v, want 100 a day over 4 days", g)
	}
	if g := GrowthFromBackups(snaps, t0.Add(-time.Hour), t0.Add(time.Hour)); g != nil {
		t.Errorf("growth over 1 h = %+v, want nil", g)
	}
}

func TestByDay_FillsEveryDay(t *testing.T) {
	snaps := []Snapshot{
		snap("p", "d", t0, 1000, 400, 300),
		snap("p", "d", t0.Add(3*time.Hour), 1000, 10, 5),
		snap("p", "d", t0.Add(2*day), 1000, 20, 10),
	}
	days := ByDay(snaps, t0.Add(-day), t0.Add(2*day+time.Hour))
	if len(days) != 4 {
		t.Fatalf("got %d days, want 4: %+v", len(days), days)
	}
	if days[0].Day != "2026-10-31" || days[0].Snapshots != 0 {
		t.Errorf("first day = %+v", days[0])
	}
	if d := days[1]; d.Day != "2026-11-01" || d.Snapshots != 2 || d.DataAddedPacked != 305 || d.LogicalBytes != 2000 {
		t.Errorf("busy day = %+v", d)
	}
	if d := days[3]; d.Day != "2026-11-03" || d.DataAdded != 20 {
		t.Errorf("last day = %+v", d)
	}
}

func TestByPolicy_LargestFirstWithLatestSize(t *testing.T) {
	snaps := []Snapshot{
		snap("a", "d", t0, 1000, 100, 50),
		snap("b", "d", t0, 5000, 900, 800),
		snap("a", "d", t0.Add(day), 1200, 300, 250),
		{DestinationID: "d", At: t0}, // imported, no summary
	}
	shares := ByPolicy(snaps)
	if len(shares) != 3 {
		t.Fatalf("got %d shares: %+v", len(shares), shares)
	}
	if shares[0].ID != "b" || shares[1].ID != "a" || shares[2].ID != "" {
		t.Errorf("order = %s, %s, %q", shares[0].ID, shares[1].ID, shares[2].ID)
	}
	a := shares[1]
	if a.SnapshotCount != 2 || a.DataAddedPacked != 300 || a.LatestLogicalBytes != 1200 || !a.LatestAt.Equal(t0.Add(day)) {
		t.Errorf("share a = %+v", a)
	}
	if shares[2].SnapshotCount != 1 || shares[2].LogicalBytes != 0 {
		t.Errorf("imported share = %+v", shares[2])
	}
}

func TestByDestination(t *testing.T) {
	shares := ByDestination([]Snapshot{snap("p", "x", t0, 1, 1, 1), snap("p", "y", t0, 1, 2, 2)})
	if len(shares) != 2 || shares[0].ID != "y" || shares[0].Name != "dest y" {
		t.Errorf("shares = %+v", shares)
	}
}
