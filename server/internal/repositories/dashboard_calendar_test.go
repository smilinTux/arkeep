package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

func TestFiringDays(t *testing.T) {
	from := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC) // a Monday
	now := time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		schedule string
		want     []string
	}{
		{"0 2 * * *", []string{"2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05", "2026-03-06", "2026-03-07", "2026-03-08", "2026-03-09"}},
		{"0 2 * * 1-5", []string{"2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05", "2026-03-06", "2026-03-09"}},
		{"*/5 * * * *", []string{"2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05", "2026-03-06", "2026-03-07", "2026-03-08", "2026-03-09"}},
		{"0 18 * * 0", []string{"2026-03-08"}}, // Sunday evening
		{"0 13 * * 1", []string{"2026-03-02"}}, // Monday 13:00: not yet on the 9th at noon
		{"not a schedule", nil},
	} {
		got := firingDays(tc.schedule, from, now, time.UTC)
		if len(got) != len(tc.want) {
			t.Errorf("firingDays(%q) = %v, want %v", tc.schedule, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("firingDays(%q) = %v, want %v", tc.schedule, got, tc.want)
				break
			}
		}
	}
}

// TestGetCalendar checks the per-day counts of the fleet and of each scope,
// the missed runs and the start of the scope.
func TestGetCalendar(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	now := today.Add(12 * time.Hour)
	day := func(n int) time.Time { return today.AddDate(0, 0, -n) }

	mk := func(v any) {
		t.Helper()
		if err := gdb.Create(v).Error; err != nil {
			t.Fatalf("create %T: %v", v, err)
		}
	}
	agentA := &db.Agent{Name: "web-01", Status: "online"}
	agentA.CreatedAt = day(30)
	agentB := &db.Agent{Name: "ci-runner", Status: "online"}
	mk(agentA)
	mk(agentB)
	nas := &db.Destination{Name: "nas", Type: "local", Config: "{}", Enabled: true}
	s3 := &db.Destination{Name: "offsite", Type: "local", Config: "{}", Enabled: true}
	mk(nas)
	mk(s3)
	policy := func(a *db.Agent, schedule string, created time.Time, dests ...*db.Destination) *db.Policy {
		t.Helper()
		p := &db.Policy{Name: "p-" + uuid.NewString(), AgentID: a.ID, Schedule: schedule, Enabled: true, Sources: `["/"]`}
		p.CreatedAt = created
		mk(p)
		for _, d := range dests {
			mk(&db.PolicyDestination{PolicyID: p.ID, DestinationID: d.ID})
		}
		return p
	}
	run := func(p *db.Policy, at time.Time, status string, results map[*db.Destination]struct {
		status string
		size   int64
	}) {
		t.Helper()
		j := &db.Job{PolicyID: &p.ID, AgentID: p.AgentID, Type: "backup", Status: status}
		j.CreatedAt = at
		mk(j)
		for d, r := range results {
			mk(&db.JobDestination{JobID: j.ID, DestinationID: d.ID, Status: r.status, SizeBytes: r.size})
		}
	}
	type res = struct {
		status string
		size   int64
	}

	p := policy(agentA, "0 2 * * *", day(8), nas, s3)
	run(p, day(8).Add(2*time.Hour), "succeeded", map[*db.Destination]res{nas: {"succeeded", 100}, s3: {"succeeded", 50}})
	run(p, day(7).Add(2*time.Hour), "failed", map[*db.Destination]res{nas: {"succeeded", 30}, s3: {"failed", 0}})
	run(p, day(6).Add(2*time.Hour), "failed", map[*db.Destination]res{nas: {"failed", 0}, s3: {"failed", 0}})
	// day 5: nothing ran
	run(p, day(4).Add(2*time.Hour), "pending", nil)
	// days 3, 2 and 1: nothing ran
	run(p, day(0).Add(2*time.Hour), "succeeded", map[*db.Destination]res{nas: {"succeeded", 1}, s3: {"succeeded", 2}})

	frequent := policy(agentB, "*/5 * * * *", day(1), nas)
	run(frequent, day(0).Add(time.Hour), "succeeded", map[*db.Destination]res{nas: {"succeeded", 7}})
	off := policy(agentB, "0 2 * * *", day(20), nas)
	if err := gdb.Model(off).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	run(p, day(12).Add(2*time.Hour), "succeeded", nil) // before a 10-day window

	type want struct{ succeeded, failed, partial, running, missed, bytes int64 }
	check := func(name string, scope CalendarScope, days map[int]want) *BackupCalendar {
		t.Helper()
		cal, err := repo.GetCalendar(ctx, scope, 10, now, time.UTC)
		if err != nil {
			t.Fatalf("%s: GetCalendar: %v", name, err)
		}
		if len(cal.Days) != 10 || cal.Days[9].Date != today.Format("2006-01-02") || cal.Days[0].Date != day(9).Format("2006-01-02") {
			t.Fatalf("%s: %d days from %s to %s, want 10 ending today", name, len(cal.Days), cal.Days[0].Date, cal.Days[len(cal.Days)-1].Date)
		}
		for n := 0; n < 10; n++ {
			d := cal.Days[9-n]
			w := days[n]
			got := want{d.Succeeded, d.Failed, d.Partial, d.Running, d.Missed, d.Bytes}
			if got != w {
				t.Errorf("%s: %d days ago (%s) = %+v, want %+v", name, n, d.Date, got, w)
			}
		}
		return cal
	}

	fleet := check("fleet", CalendarScope{}, map[int]want{
		8: {succeeded: 1, bytes: 150},
		7: {failed: 1, partial: 1, bytes: 30},
		6: {failed: 1},
		5: {missed: 1},
		4: {running: 1},
		3: {missed: 1},
		2: {missed: 1},
		1: {missed: 2}, // the daily policy and the frequent one, created that day
		0: {succeeded: 2, bytes: 10},
	})
	if fleet.Since == nil || !fleet.Since.Equal(day(30)) {
		t.Errorf("fleet since = %v, want the first agent %v", fleet.Since, day(30))
	}

	cal := check("policy", CalendarScope{PolicyID: &p.ID}, map[int]want{
		8: {succeeded: 1, bytes: 150},
		7: {failed: 1, partial: 1, bytes: 30},
		6: {failed: 1},
		5: {missed: 1},
		4: {running: 1},
		3: {missed: 1},
		2: {missed: 1},
		1: {missed: 1},
		0: {succeeded: 1, bytes: 3},
	})
	if cal.Since == nil || !cal.Since.Equal(day(8)) {
		t.Errorf("policy since = %v, want %v", cal.Since, day(8))
	}

	check("agent", CalendarScope{AgentID: &agentB.ID}, map[int]want{
		1: {missed: 1},
		0: {succeeded: 1, bytes: 7},
	})

	// A destination counts its own results: the partial run failed there.
	check("destination", CalendarScope{DestinationID: &s3.ID}, map[int]want{
		8: {succeeded: 1, bytes: 50},
		7: {failed: 1},
		6: {failed: 1},
		5: {missed: 1},
		3: {missed: 1},
		2: {missed: 1},
		1: {missed: 1},
		0: {succeeded: 1, bytes: 2},
	})

	missing := uuid.New()
	if _, err := repo.GetCalendar(ctx, CalendarScope{PolicyID: &missing}, 10, now, time.UTC); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown policy: err = %v, want ErrNotFound", err)
	}
	for _, days := range []int{0, MaxCalendarDays + 1} {
		if _, err := repo.GetCalendar(ctx, CalendarScope{}, days, now, time.UTC); err == nil {
			t.Errorf("GetCalendar(%d days) succeeded, want an error", days)
		}
	}
}
