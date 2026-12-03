package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

func TestSnapshotRepository_ListGroups(t *testing.T) {
	f, dests := newSnapshotFixture(t, 1)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	add := func(host string, ago time.Duration, size int64, withPolicy bool) {
		t.Helper()
		s := &db.Snapshot{DestinationID: dests[0], SnapshotID: host + ago.String(), Hostname: host,
			SnapshotAt: now.Add(-ago), SizeBytes: size, Tags: "[]", Sources: "[]"}
		if withPolicy {
			s.PolicyID = &f.policy.ID
		}
		if err := f.repo.Create(ctx, s); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	day := 24 * time.Hour
	add("web-01", time.Hour, 100, true)
	add("web-01", day+time.Hour, 50, true)
	add("web-02", 3*day, 7, true)
	// A backup job records no hostname: the snapshot is on its agent's host.
	add("", 2*time.Hour, 1, true)
	add("old-nas", 10*day, 5, false)

	from := now.Add(-7 * day)
	groups, err := f.repo.ListGroups(ctx, SnapshotFilter{}, from, 7)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 4 {
		t.Fatalf("groups = %d, want 4", len(groups))
	}
	g := groups[0]
	if g.Hostname != "web-01" || g.PolicyName != "p" || g.Count != 2 || g.SizeBytes != 150 || g.PolicyDeleted {
		t.Errorf("first group = %+v", g)
	}
	if !g.LastAt.Equal(now.Add(-time.Hour)) || !g.FirstAt.Equal(now.Add(-day-time.Hour)) {
		t.Errorf("first_at %v, last_at %v", g.FirstAt, g.LastAt)
	}
	if want := []int64{0, 0, 0, 0, 0, 1, 1}; !equalInts(g.Timeline, want) {
		t.Errorf("timeline = %v, want %v", g.Timeline, want)
	}
	if groups[1].Hostname != "host" || groups[1].Count != 1 {
		t.Errorf("second group = %+v, want the agent's host", groups[1])
	}
	if groups[3].PolicyID != nil || groups[3].Hostname != "old-nas" || !equalInts(groups[3].Timeline, make([]int64, 7)) {
		t.Errorf("last group = %+v", groups[3])
	}

	host := "host"
	rows, total, err := f.repo.ListFiltered(ctx, SnapshotFilter{Hostname: &host}, ListOptions{Limit: 10})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].Hostname != "" {
		t.Errorf("snapshots of the agent's host = %d of %d, err %v", len(rows), total, err)
	}

	only, err := f.repo.ListGroups(ctx, SnapshotFilter{NoPolicy: true}, from, 0)
	if err != nil || len(only) != 1 || only[0].Hostname != "old-nas" || len(only[0].Timeline) != 0 {
		t.Errorf("no policy groups = %+v, err %v", only, err)
	}
}

func equalInts(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
