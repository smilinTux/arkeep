package unusual

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/notification"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

const mib = 1 << 20

var end = time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)

// snap is a snapshot of files files and size bytes, added of them new to the
// repository, with churn new or changed files.
func snap(files, size, added, churn int64) db.Snapshot {
	return db.Snapshot{FileCount: files, SnapshotSummary: db.SnapshotSummary{
		BackupEnd: &end, TotalBytesProcessed: size, DataAdded: added, FilesChanged: churn,
	}}
}

func times(n int, s db.Snapshot) []db.Snapshot {
	out := make([]db.Snapshot, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestJudge(t *testing.T) {
	usual := snap(5000, 1000*mib, 5*mib, 20)
	accepted := snap(100, 10*mib, 0, 0)
	accepted.UnusualAcceptedAt = &end
	noSummary := snap(0, 0, 0, 0)
	noSummary.BackupEnd = nil
	outlier := append(times(6, usual), snap(50000, 9000*mib, 9000*mib, 50000))

	tests := []struct {
		name    string
		s       db.Snapshot
		history []db.Snapshot
		want    []string
	}{
		{"an ordinary run", snap(5010, 1002*mib, 7*mib, 30), times(10, usual), nil},
		{"the disk is not mounted", snap(0, 0, 0, 0), times(10, usual), []string{ReasonFilesMissing, ReasonSizeDropped}},
		{"a third of the files gone", snap(3300, 900*mib, mib, 5), times(10, usual), []string{ReasonFilesMissing}},
		{"a fifth of the files gone", snap(4000, 800*mib, mib, 5), times(10, usual), nil},
		{"a few files of a small folder gone", snap(20, 4*mib, 0, 0), times(10, snap(60, 5*mib, 0, 0)), nil},
		{"a small folder emptied", snap(0, 0, 0, 0), times(10, snap(3, 100, 0, 0)), []string{ReasonFilesMissing}},
		{"an empty database dump", snap(1, 300, 300, 1), times(10, snap(1, 40*mib, 38*mib, 1)), []string{ReasonSizeDropped}},
		{"every file encrypted in place", snap(5000, 1000*mib, 990*mib, 5000), times(10, usual), []string{ReasonMostlyNewData}},
		{"many small files encrypted", snap(900, 5*mib, 5*mib, 900), times(10, snap(900, 5*mib, 0, 1)), []string{ReasonMostlyNewData}},
		{"a disk image encrypted", snap(1, 32000*mib, 31000*mib, 1), times(10, snap(1, 32000*mib, 900*mib, 1)), []string{ReasonMostlyNewData}},
		{"a compressed dump is always new", snap(1, 400*mib, 400*mib, 1), times(10, snap(1, 390*mib, 390*mib, 1)), nil},
		{"one changed file of a tiny folder", snap(3, 2*mib, 1*mib, 1), times(10, snap(3, 2*mib, 0, 0)), nil},
		{"growth is fine", snap(9000, 1200*mib, 200*mib, 4000), times(10, usual), nil},
		{"one odd run does not move what is usual", snap(5000, 1000*mib, 5*mib, 20), outlier, nil},
		{"too little to compare with", snap(0, 0, 0, 0), times(4, usual), nil},
		{"like the accepted one", snap(100, 10*mib, 0, 0), append([]db.Snapshot{accepted}, times(10, usual)...), nil},
		{"compared with the accepted one", snap(0, 0, 0, 0), append([]db.Snapshot{accepted}, times(10, usual)...),
			[]string{ReasonFilesMissing, ReasonSizeDropped}},
		{"no summary", noSummary, times(10, usual), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			if f := Judge(&tt.s, tt.history); f != nil {
				got = f.Reasons
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("reasons = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestNewDataIsAtMostEverything: restic counts the folder listings as added
// data too, which must not read as more than all of the data.
func TestNewDataIsAtMostEverything(t *testing.T) {
	s := snap(300, 6*mib, 7*mib, 300)
	f := Judge(&s, times(10, snap(300, 6*mib, 0, 0)))
	if f == nil || f.NewDataPercent != 100 {
		t.Fatalf("finding = %+v, want 100%% new data", f)
	}
	if got, want := f.String(), "New data: 100%, usually about 0%."; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

type fakeNotifier struct{ sent []notification.UnusualBackup }

func (f *fakeNotifier) NotifyBackupUnusual(_ context.Context, b notification.UnusualBackup) error {
	f.sent = append(f.sent, b)
	return nil
}

// TestWatcher runs a policy with two destinations through an emptied source:
// one alert for both, retention held on each, and after the review what is
// left is the new normal.
func TestWatcher(t *testing.T) {
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	gdb := dbtest.New(t)
	policies, dests := repositories.NewPolicyRepository(gdb), repositories.NewDestinationRepository(gdb)
	agent := &db.Agent{Name: "agent"}
	if err := repositories.NewAgentRepository(gdb).Create(ctx, agent); err != nil {
		t.Fatal(err)
	}
	policy := &db.Policy{Name: "nightly", AgentID: agent.ID, Schedule: "@daily", Sources: `["/data"]`}
	if err := policies.Create(ctx, policy); err != nil {
		t.Fatal(err)
	}
	var targets []*db.Destination
	for _, name := range []string{"nas", "offsite"} {
		d := &db.Destination{Name: name, Type: "local", Config: "{}", Enabled: true}
		if err := dests.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, d)
	}
	n := &fakeNotifier{}
	repo := NewWatcher(policies, dests, n, zap.NewNop()).Snapshots(repositories.NewSnapshotRepository(gdb))

	at, count := end, 0
	run := func(sources string, files int64) []*db.Snapshot {
		t.Helper()
		at = at.Add(24 * time.Hour)
		var out []*db.Snapshot
		for _, d := range targets {
			count++
			s := snap(files, files*mib, 0, 0)
			s.PolicyID, s.DestinationID, s.Sources, s.SnapshotAt = &policy.ID, d.ID, sources, at
			s.SnapshotID = fmt.Sprintf("snap%d", count)
			if err := repo.Create(ctx, &s); err != nil {
				t.Fatal(err)
			}
			out = append(out, &s)
		}
		return out
	}
	held := func() int {
		t.Helper()
		total := 0
		for _, d := range targets {
			ids, err := dests.ListUnusualPolicyIDs(ctx, d.ID)
			if err != nil {
				t.Fatal(err)
			}
			total += len(ids)
		}
		return total
	}

	for range 5 {
		run(`["/data"]`, 1000)
	}
	if len(n.sent) != 0 || held() != 0 {
		t.Fatalf("ordinary runs: %d alerts, %d held", len(n.sent), held())
	}

	first := run(`["/data"]`, 0)
	if Parse(first[0].Unusual) == nil || Parse(first[1].Unusual) == nil {
		t.Fatalf("the empty snapshots are not marked: %q, %q", first[0].Unusual, first[1].Unusual)
	}
	if len(n.sent) != 1 || held() != 2 {
		t.Fatalf("empty run: %d alerts, held on %d destinations; want 1 and 2", len(n.sent), held())
	}
	if a := n.sent[0]; a.PolicyName != "nightly" || a.DestinationName != "nas" || a.SnapshotID != first[0].ID ||
		!strings.Contains(a.Found, "Files: 0, usually about 1000.") {
		t.Errorf("alert = %+v", a)
	}
	// The next empty run is still unusual, and not reported again.
	second := run(`["/data"]`, 0)
	if second[0].Unusual == "" || len(n.sent) != 1 {
		t.Errorf("second empty run: unusual = %q, %d alerts", second[0].Unusual, len(n.sent))
	}
	// Other sources have nothing to be compared with yet.
	if s := run(`["/data","/etc"]`, 5); s[0].Unusual != "" {
		t.Errorf("changed sources: unusual = %q", s[0].Unusual)
	}

	// Accepting the first leaves the second open; accepting that one clears
	// both destinations.
	if marked, err := repo.AcceptUnusual(ctx, first[0], at); err != nil || marked != 2 || held() != 2 {
		t.Fatalf("accept the first: marked %d (%v), held on %d", marked, err, held())
	}
	if marked, err := repo.AcceptUnusual(ctx, second[0], at); err != nil || marked != 2 || held() != 0 {
		t.Fatalf("accept the second: marked %d (%v), held on %d", marked, err, held())
	}
	if s := run(`["/data"]`, 0); s[0].Unusual != "" || len(n.sent) != 1 {
		t.Errorf("after the review: unusual = %q, %d alerts", s[0].Unusual, len(n.sent))
	}
	// The files come back: no alarm. They vanish again: a new one.
	for range 5 {
		if s := run(`["/data"]`, 1000); s[0].Unusual != "" {
			t.Errorf("files back: unusual = %q", s[0].Unusual)
		}
	}
	if s := run(`["/data"]`, 0); s[0].Unusual == "" || len(n.sent) != 2 {
		t.Errorf("vanished again: unusual = %q, %d alerts", s[0].Unusual, len(n.sent))
	}
}
