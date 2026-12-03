package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestGetActivity checks that the dashboard activity window has one entry per
// UTC day, oldest first and ending today, that jobs are counted on the day
// they were created and bytes on the day their destination run ended, and
// that jobs and runs outside the window or not finished are left out.
func TestGetActivity(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()

	agent := newTestAgentForRetention(t, NewAgentRepository(gdb), "activity-agent")
	dest := &db.Destination{Name: "activity-dest", Type: "local", Config: "{}", Enabled: true}
	if err := NewDestinationRepository(gdb).Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}

	today := time.Now().UTC().Truncate(24 * time.Hour)
	at := func(daysAgo int) time.Time { return today.AddDate(0, 0, -daysAgo).Add(90 * time.Minute) }

	// job creates a job of status daysAgo days back, and its destination run
	// with size bytes added when the job succeeded.
	job := func(daysAgo int, status string, size int64) *db.Job {
		t.Helper()
		when := at(daysAgo)
		j := &db.Job{AgentID: agent.ID, Type: "backup", Status: status}
		j.CreatedAt = when
		if err := gdb.Create(j).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
		jd := &db.JobDestination{JobID: j.ID, DestinationID: dest.ID, Status: status, SizeBytes: size}
		if status == "succeeded" || status == "failed" {
			jd.EndedAt = &when
		}
		if err := gdb.Create(jd).Error; err != nil {
			t.Fatalf("create job destination: %v", err)
		}
		return j
	}

	job(0, "succeeded", 100)
	job(0, "failed", 0)
	// A failed job that still landed on a second destination: partial.
	partial := job(0, "failed", 0)
	other := &db.Destination{Name: "activity-other", Type: "local", Config: "{}", Enabled: true}
	if err := NewDestinationRepository(gdb).Create(ctx, other); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	ended := at(0)
	if err := gdb.Create(&db.JobDestination{JobID: partial.ID, DestinationID: other.ID, Status: "succeeded", SizeBytes: 7, EndedAt: &ended}).Error; err != nil {
		t.Fatalf("create job destination: %v", err)
	}
	job(0, "running", 0) // not finished: not counted
	job(2, "succeeded", 50)
	job(2, "succeeded", 25)
	job(13, "failed", 0)
	job(14, "succeeded", 999) // one day before a 14-day window

	activity, err := repo.GetActivity(ctx, 14)
	if err != nil {
		t.Fatalf("GetActivity: %v", err)
	}
	if len(activity.Jobs) != 14 || len(activity.Size) != 14 {
		t.Fatalf("got %d job days and %d size days, want 14 each", len(activity.Jobs), len(activity.Size))
	}
	if first, want := activity.Jobs[0].Date, today.AddDate(0, 0, -13).Format("2006-01-02"); first != want {
		t.Errorf("first day = %s, want %s", first, want)
	}
	if last, want := activity.Jobs[13].Date, today.Format("2006-01-02"); last != want {
		t.Errorf("last day = %s, want today %s", last, want)
	}
	for i := range activity.Jobs {
		if activity.Jobs[i].Date != activity.Size[i].Date {
			t.Fatalf("day %d: jobs on %s but size on %s", i, activity.Jobs[i].Date, activity.Size[i].Date)
		}
	}

	check := func(i int, succeeded, failed, partial, size int64) {
		t.Helper()
		j, s := activity.Jobs[i], activity.Size[i]
		if j.Succeeded != succeeded || j.Failed != failed || j.Partial != partial || s.SizeBytes != size {
			t.Errorf("%s: succeeded %d, failed %d, partial %d, size %d; want %d, %d, %d, %d",
				j.Date, j.Succeeded, j.Failed, j.Partial, s.SizeBytes, succeeded, failed, partial, size)
		}
	}
	check(13, 1, 2, 1, 107) // today: one partial among the two failed
	check(11, 2, 0, 0, 75)  // two days ago
	check(0, 0, 1, 0, 0)    // 13 days ago: first day of the window
	check(5, 0, 0, 0, 0)    // a day without jobs

	// The 7-day window of GetStats is the tail of the same series.
	stats, err := repo.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if len(stats.JobActivity) != DefaultActivityDays {
		t.Fatalf("GetStats job activity has %d days, want %d", len(stats.JobActivity), DefaultActivityDays)
	}
	if got := stats.JobActivity[DefaultActivityDays-1]; got != activity.Jobs[13] {
		t.Errorf("GetStats today = %+v, want %+v", got, activity.Jobs[13])
	}
}

func TestGetActivityRejectsWindowOutOfRange(t *testing.T) {
	repo := NewDashboardRepository(newTestDB(t))
	for _, days := range []int{0, -1, MaxActivityDays + 1} {
		if _, err := repo.GetActivity(context.Background(), days); err == nil {
			t.Errorf("GetActivity(%d) succeeded, want an error", days)
		}
	}
}
