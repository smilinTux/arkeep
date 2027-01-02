package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

func TestStaleLimit(t *testing.T) {
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC) // a Wednesday
	for _, tc := range []struct {
		schedule string
		want     time.Duration
	}{
		{"0 2 * * *", 48 * time.Hour},      // daily: two missed runs
		{"0 2 * * 1-5", 144 * time.Hour},   // weekdays: the weekend is the longest gap
		{"0 3 * * 0", 14 * 24 * time.Hour}, // weekly
		{"*/5 * * * *", 2 * time.Hour},     // every 5 minutes: the minimum
		{"30 */7 * * *", 14 * time.Hour},   // 00:30, 07:30, 14:30, 21:30: longest gap 7 h
		{"not a schedule", 0},              // unparseable: not watched
		{"0 0 30 2 *", 0},                  // never fires
		{"CRON_TZ=Europe/Rome 0 2 * * *", 48 * time.Hour},
	} {
		if got := StaleLimit(tc.schedule, time.UTC, now); got != tc.want {
			t.Errorf("StaleLimit(%q) = %v, want %v", tc.schedule, got, tc.want)
		}
	}
}

func TestJudgePolicy(t *testing.T) {
	now := time.Now().UTC()
	ago := func(h int) *time.Time { at := now.Add(-time.Duration(h) * time.Hour); return &at }
	for _, tc := range []struct {
		name string
		p    PolicyHealth
		want string
	}{
		{"disabled is idle whatever happened", PolicyHealth{Enabled: false, LastJob: &HealthJob{Status: "failed"}}, HealthIdle},
		{"last run saved nothing", PolicyHealth{Enabled: true, LastSuccessAt: ago(30), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "failed"}}, HealthFailing},
		{"failing outranks stale", PolicyHealth{Enabled: true, LastSuccessAt: ago(100), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "failed"}}, HealthFailing},
		{"no copy within the limit", PolicyHealth{Enabled: true, LastSuccessAt: ago(49), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "succeeded"}}, HealthStale},
		{"never backed up, created long ago", PolicyHealth{Enabled: true, ExpectedSince: now.Add(-72 * time.Hour), StaleLimit: 48 * time.Hour}, HealthStale},
		{"partial success", PolicyHealth{Enabled: true, LastSuccessAt: ago(1), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "failed", Partial: true}}, HealthWarning},
		{"last restore test failed", PolicyHealth{Enabled: true, Running: true, LastSuccessAt: ago(1), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "succeeded"}, FailedRestoreTest: &FailedRestoreTest{}}, HealthWarning},
		{"running after a success", PolicyHealth{Enabled: true, Running: true, LastSuccessAt: ago(20), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "succeeded"}}, HealthRunning},
		{"recent success", PolicyHealth{Enabled: true, LastSuccessAt: ago(20), StaleLimit: 48 * time.Hour, LastJob: &HealthJob{Status: "succeeded"}}, HealthHealthy},
		{"new, nothing due yet", PolicyHealth{Enabled: true, ExpectedSince: now.Add(-time.Hour), StaleLimit: 48 * time.Hour}, HealthIdle},
		{"unwatched schedule keeps its last verdict", PolicyHealth{Enabled: true, LastSuccessAt: ago(1000), LastJob: &HealthJob{Status: "succeeded"}}, HealthHealthy},
		{"reported overdue, nothing since", PolicyHealth{Enabled: true, LastSuccessAt: ago(5), StaleLimit: 48 * time.Hour, StaleSince: ago(1), LastJob: &HealthJob{Status: "succeeded"}}, HealthStale},
		{"reported overdue, saved since", PolicyHealth{Enabled: true, LastSuccessAt: ago(1), StaleLimit: 48 * time.Hour, StaleSince: ago(2), LastJob: &HealthJob{Status: "succeeded"}}, HealthHealthy},
		{"failing outranks reported overdue", PolicyHealth{Enabled: true, LastSuccessAt: ago(5), StaleSince: ago(1), LastJob: &HealthJob{Status: "failed"}}, HealthFailing},
	} {
		if got := judgePolicy(&tc.p, now); got != tc.want {
			t.Errorf("%s: judgePolicy = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPolicyStaleLimit(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		setting  int
		schedule string
		want     time.Duration
	}{
		{1, "0 0 1 1 *", time.Hour},                 // its own limit, not the yearly schedule's
		{db.StaleAuto, "0 2 * * *", 48 * time.Hour}, // derived from the schedule
		{db.StaleOff, "0 2 * * *", 48 * time.Hour},  // alerts off: the dashboard still judges
		{db.StaleAuto, "not a schedule", 0},
	} {
		if got := policyStaleLimit(tc.setting, tc.schedule, time.UTC, now); got != tc.want {
			t.Errorf("policyStaleLimit(%d, %q) = %v, want %v", tc.setting, tc.schedule, got, tc.want)
		}
	}
}

// TestGetHealthHonoursThePolicyOverdueLimit: a policy on a yearly schedule
// with its own one hour limit is stale two hours after its last copy, as the
// overdue alerts say, and so is one the alerts already reported.
func TestGetHealthHonoursThePolicyOverdueLimit(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	twoHoursAgo := now.Add(-2 * time.Hour)

	a := &db.Agent{Name: "host", Status: "online"}
	if err := gdb.Create(a).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}
	d := &db.Destination{Name: "nas", Type: "local", Config: "{}", Enabled: true}
	if err := gdb.Create(d).Error; err != nil {
		t.Fatalf("create destination: %v", err)
	}
	mk := func(name string, staleAfter int) *db.Policy {
		t.Helper()
		p := &db.Policy{Name: name, AgentID: a.ID, Schedule: "0 0 1 1 *", Enabled: true, Sources: `["/data"]`, StaleAfterHours: staleAfter}
		p.CreatedAt = now.Add(-72 * time.Hour)
		if err := gdb.Create(p).Error; err != nil {
			t.Fatalf("create policy: %v", err)
		}
		j := &db.Job{PolicyID: &p.ID, AgentID: a.ID, Type: "backup", Status: "succeeded", StartedAt: &twoHoursAgo, EndedAt: &twoHoursAgo}
		j.CreatedAt = twoHoursAgo
		if err := gdb.Create(j).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
		if err := gdb.Create(&db.JobDestination{JobID: j.ID, DestinationID: d.ID, Status: "succeeded", EndedAt: &twoHoursAgo}).Error; err != nil {
			t.Fatalf("create job destination: %v", err)
		}
		return p
	}
	custom := mk("custom-limit", 1)
	auto := mk("auto-limit", db.StaleAuto)
	reported := mk("reported", db.StaleAuto)
	since := now.Add(-time.Hour)
	if _, err := NewPolicyRepository(gdb).SetStaleSince(ctx, reported.ID, &since); err != nil {
		t.Fatalf("SetStaleSince: %v", err)
	}

	health, err := repo.GetHealth(ctx, now, time.UTC)
	if err != nil {
		t.Fatalf("GetHealth: %v", err)
	}
	if len(health.Machines) != 1 {
		t.Fatalf("machines = %d, want 1", len(health.Machines))
	}
	m := health.Machines[0]
	if m.Health != HealthStale {
		t.Errorf("machine health = %q, want stale", m.Health)
	}
	got := map[uuid.UUID]PolicyHealth{}
	for _, p := range m.Policies {
		got[p.PolicyID] = p
	}
	if p := got[custom.ID]; p.Health != HealthStale || p.StaleLimit != time.Hour {
		t.Errorf("custom-limit = %q, limit %v; want stale, 1h", p.Health, p.StaleLimit)
	}
	if p := got[auto.ID]; p.Health != HealthHealthy {
		t.Errorf("auto-limit = %q, want healthy (yearly schedule)", p.Health)
	}
	if p := got[reported.ID]; p.Health != HealthStale || p.StaleSince == nil {
		t.Errorf("reported = %q, stale since %v; want stale", p.Health, p.StaleSince)
	}
}

// TestGetHealthReportsFailedRestoreTests: a policy whose last restore test
// failed on a destination needs attention until a test passes there, unless
// its restore tests are turned off.
func TestGetHealthReportsFailedRestoreTests(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	hourAgo, dayAgo := now.Add(-time.Hour), now.Add(-24*time.Hour)

	a := &db.Agent{Name: "host", Status: "online"}
	if err := gdb.Create(a).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}
	var dests []*db.Destination
	for _, name := range []string{"nas", "offsite", "usb"} {
		d := &db.Destination{Name: name, Type: "local", Config: "{}", Enabled: true}
		if err := gdb.Create(d).Error; err != nil {
			t.Fatalf("create destination: %v", err)
		}
		dests = append(dests, d)
	}
	p := &db.Policy{Name: "web", AgentID: a.ID, Schedule: "0 2 * * *", Enabled: true, Sources: `["/data"]`, RestoreTestMode: restoretest.ModeRestore}
	if err := gdb.Create(p).Error; err != nil {
		t.Fatalf("create policy: %v", err)
	}
	j := &db.Job{PolicyID: &p.ID, AgentID: a.ID, Type: "backup", Status: "succeeded", StartedAt: &hourAgo, EndedAt: &hourAgo}
	if err := gdb.Create(j).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := gdb.Create(&db.JobDestination{JobID: j.ID, DestinationID: dests[0].ID, Status: "succeeded", EndedAt: &hourAgo}).Error; err != nil {
		t.Fatalf("create job destination: %v", err)
	}
	test := uuid.New()
	for i, pd := range []db.PolicyDestination{
		{LastRestoreTestStatus: restoretest.StatusFailed, LastRestoreTestAt: &hourAgo},
		{LastRestoreTestStatus: restoretest.StatusFailed, LastRestoreTestAt: &dayAgo, LastRestoreTestJobID: &test},
		{LastRestoreTestStatus: restoretest.StatusPassed, LastRestoreTestAt: &dayAgo},
	} {
		pd.PolicyID, pd.DestinationID = p.ID, dests[i].ID
		if err := gdb.Create(&pd).Error; err != nil {
			t.Fatalf("create policy destination: %v", err)
		}
	}
	judge := func() PolicyHealth {
		t.Helper()
		health, err := repo.GetHealth(ctx, now, time.UTC)
		if err != nil {
			t.Fatalf("GetHealth: %v", err)
		}
		if got := health.Machines[0]; got.Health != got.Policies[0].Health {
			t.Errorf("machine = %q, its policy = %q", got.Health, got.Policies[0].Health)
		}
		return health.Machines[0].Policies[0]
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := gdb.Exec(sql, args...).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	got := judge()
	if f := got.FailedRestoreTest; got.Health != HealthWarning || f == nil || f.Name != "offsite" ||
		f.JobID == nil || *f.JobID != test || f.At == nil || !f.At.Equal(dayAgo) {
		t.Errorf("failed tests: health %q, %+v; want warning, the oldest failure (offsite)", got.Health, f)
	}
	exec(`UPDATE destinations SET enabled = ? WHERE name = ?`, false, "offsite")
	if got := judge(); got.Health != HealthWarning || got.FailedRestoreTest == nil || got.FailedRestoreTest.Name != "nas" {
		t.Errorf("offsite disabled: health %q, %+v; want warning, nas", got.Health, got.FailedRestoreTest)
	}
	exec(`UPDATE policies SET restore_test_mode = ?`, restoretest.ModeOff)
	if got := judge(); got.Health != HealthHealthy || got.FailedRestoreTest != nil {
		t.Errorf("tests off: health %q, %+v; want healthy, none", got.Health, got.FailedRestoreTest)
	}
	exec(`UPDATE policies SET restore_test_mode = ?`, restoretest.ModeRestore)
	exec(`UPDATE policy_destinations SET last_restore_test_status = ?`, restoretest.StatusPassed)
	if got := judge(); got.Health != HealthHealthy || got.FailedRestoreTest != nil {
		t.Errorf("tests passed: health %q, %+v; want healthy, none", got.Health, got.FailedRestoreTest)
	}
}

// TestGetHealth builds a small fleet with one machine in each state and
// checks the verdicts, their order and the facts behind them.
func TestGetHealth(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }

	agent := func(name string) *db.Agent {
		t.Helper()
		a := &db.Agent{Name: name, Status: "online"}
		if err := gdb.Create(a).Error; err != nil {
			t.Fatalf("create agent: %v", err)
		}
		return a
	}
	dest := func(name string) *db.Destination {
		t.Helper()
		d := &db.Destination{Name: name, Type: "local", Config: "{}", Enabled: true}
		if err := gdb.Create(d).Error; err != nil {
			t.Fatalf("create destination: %v", err)
		}
		return d
	}
	policy := func(a *db.Agent, name string, createdHoursAgo int, dests ...*db.Destination) *db.Policy {
		t.Helper()
		p := &db.Policy{Name: name, AgentID: a.ID, Schedule: "0 2 * * *", Enabled: true, Sources: `["/data"]`}
		p.CreatedAt = ago(createdHoursAgo)
		if err := gdb.Create(p).Error; err != nil {
			t.Fatalf("create policy: %v", err)
		}
		for _, d := range dests {
			if err := gdb.Create(&db.PolicyDestination{PolicyID: p.ID, DestinationID: d.ID}).Error; err != nil {
				t.Fatalf("create policy destination: %v", err)
			}
		}
		return p
	}
	// run records a backup of p hoursAgo hours back with one result per
	// destination; the job fails unless every destination succeeded.
	run := func(p *db.Policy, hoursAgo int, results map[*db.Destination]string) *db.Job {
		t.Helper()
		at := ago(hoursAgo)
		status := "succeeded"
		for _, s := range results {
			if s != "succeeded" {
				status = "failed"
			}
		}
		j := &db.Job{PolicyID: &p.ID, AgentID: p.AgentID, Type: "backup", Status: status, StartedAt: &at, EndedAt: &at}
		j.CreatedAt = at
		if err := gdb.Create(j).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
		for d, s := range results {
			if err := gdb.Create(&db.JobDestination{JobID: j.ID, DestinationID: d.ID, Status: s, EndedAt: &at}).Error; err != nil {
				t.Fatalf("create job destination: %v", err)
			}
		}
		return j
	}

	nas, s3 := dest("nas"), dest("offsite")

	healthy := agent("web-01")
	pHealthy := policy(healthy, "Web files", 240, nas)
	run(pHealthy, 27, map[*db.Destination]string{nas: "succeeded"})
	run(pHealthy, 3, map[*db.Destination]string{nas: "succeeded"})

	failing := agent("db-01")
	pFailing := policy(failing, "Database", 240, nas, s3)
	run(pFailing, 72, map[*db.Destination]string{nas: "succeeded", s3: "succeeded"})
	run(pFailing, 48, map[*db.Destination]string{nas: "failed", s3: "failed"})
	lastFailed := run(pFailing, 24, map[*db.Destination]string{nas: "failed", s3: "failed"})

	partial := agent("nas-01")
	pPartial := policy(partial, "Shared documents", 240, nas, s3)
	run(pPartial, 72, map[*db.Destination]string{nas: "succeeded", s3: "succeeded"})
	run(pPartial, 25, map[*db.Destination]string{nas: "succeeded", s3: "failed"})
	lastPartial := run(pPartial, 1, map[*db.Destination]string{nas: "succeeded", s3: "failed"})

	stale := agent("laptop-ana")
	pStale := policy(stale, "Home folder", 240, nas)
	run(pStale, 120, map[*db.Destination]string{nas: "succeeded"})

	busy := agent("ci-runner")
	policy(busy, "Fresh policy", 1, nas) // nothing due yet: idle
	pRunning := policy(busy, "Build cache", 240, nas)
	run(pRunning, 20, map[*db.Destination]string{nas: "succeeded"})
	if err := gdb.Create(&db.Job{PolicyID: &pRunning.ID, AgentID: busy.ID, Type: "backup", Status: "waiting"}).Error; err != nil {
		t.Fatal(err)
	}
	runningJob := &db.Job{PolicyID: &pRunning.ID, AgentID: busy.ID, Type: "backup", Status: "running"}
	if err := gdb.Create(runningJob).Error; err != nil {
		t.Fatalf("create running job: %v", err)
	}
	pOff := policy(busy, "Old disabled", 240, nas)
	run(pOff, 2, map[*db.Destination]string{nas: "failed"})
	if err := gdb.Model(pOff).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable policy: %v", err)
	}

	agent("new-box") // no policies at all
	gone := agent("retired")
	if err := gdb.Delete(gone).Error; err != nil {
		t.Fatalf("delete agent: %v", err)
	}

	health, err := repo.GetHealth(ctx, now, time.UTC)
	if err != nil {
		t.Fatalf("GetHealth: %v", err)
	}

	var order []string
	byName := map[string]MachineHealth{}
	for _, m := range health.Machines {
		order = append(order, m.Name+":"+m.Health)
		byName[m.Name] = m
	}
	want := []string{"db-01:failing", "laptop-ana:stale", "nas-01:warning", "ci-runner:running", "web-01:healthy", "new-box:idle"}
	if len(order) != len(want) {
		t.Fatalf("machines = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("machines = %v, want %v", order, want)
		}
	}

	// A machine's last good backup is its newest copy.
	if m := byName["web-01"]; m.LastSuccessAt == nil || !m.LastSuccessAt.Equal(ago(3)) {
		t.Errorf("web-01 last success = %v, want %v", m.LastSuccessAt, ago(3))
	}
	if m := byName["new-box"]; m.LastSuccessAt != nil || len(m.Policies) != 0 || len(m.Days) != HealthDays {
		t.Errorf("new-box = %+v, want no success, no policies and %d empty days", m, HealthDays)
	}

	// The failing policy: both destinations failing since the first failed
	// run, two runs each, the last job named.
	pf := byName["db-01"].Policies[0]
	if pf.LastJob == nil || pf.LastJob.ID != lastFailed.ID || pf.LastJob.Partial {
		t.Errorf("db-01 last job = %+v, want %s, not partial", pf.LastJob, lastFailed.ID)
	}
	if len(pf.FailingDestinations) != 2 {
		t.Fatalf("db-01 failing destinations = %+v, want 2", pf.FailingDestinations)
	}
	for _, f := range pf.FailingDestinations {
		if !f.Since.Equal(ago(48)) || f.Runs != 2 {
			t.Errorf("db-01 %s failing since %v (%d runs), want %v (2 runs)", f.Name, f.Since, f.Runs, ago(48))
		}
	}
	if pf.StaleLimit != 48*time.Hour {
		t.Errorf("daily stale limit = %v, want 48h", pf.StaleLimit)
	}

	// The partial policy: a copy an hour ago, only the offsite failing.
	pp := byName["nas-01"].Policies[0]
	if pp.LastJob == nil || pp.LastJob.ID != lastPartial.ID || !pp.LastJob.Partial {
		t.Errorf("nas-01 last job = %+v, want %s, partial", pp.LastJob, lastPartial.ID)
	}
	if pp.LastSuccessAt == nil || !pp.LastSuccessAt.Equal(ago(1)) {
		t.Errorf("nas-01 last success = %v, want %v", pp.LastSuccessAt, ago(1))
	}
	if len(pp.FailingDestinations) != 1 || pp.FailingDestinations[0].DestinationID != s3.ID ||
		!pp.FailingDestinations[0].Since.Equal(ago(25)) || pp.FailingDestinations[0].Runs != 2 {
		t.Errorf("nas-01 failing destinations = %+v, want offsite since %v, 2 runs", pp.FailingDestinations, ago(25))
	}

	// The machine with a running backup: worst first, the disabled policy
	// listed but idle and not counted.
	ci := byName["ci-runner"].Policies
	if len(ci) != 3 || ci[0].PolicyID != pRunning.ID || !ci[0].Running || ci[1].Health != HealthIdle || ci[2].Health != HealthIdle {
		t.Errorf("ci-runner policies = %+v", ci)
	}
	if ci[0].RunningJobID == nil || *ci[0].RunningJobID != runningJob.ID || ci[1].RunningJobID != nil {
		t.Errorf("running jobs = %v, %v, want the one that runs (%s) and none", ci[0].RunningJobID, ci[1].RunningJobID, runningJob.ID)
	}

	// Days: the outcomes of each machine's backups per UTC day.
	day := func(m MachineHealth, at time.Time) DayJobActivity {
		t.Helper()
		for _, d := range m.Days {
			if d.Date == at.Format("2006-01-02") {
				return d
			}
		}
		t.Fatalf("%s has no day %s", m.Name, at.Format("2006-01-02"))
		return DayJobActivity{}
	}
	if d := day(byName["nas-01"], ago(1)); d.Failed < 1 || d.Partial != d.Failed {
		t.Errorf("nas-01 day of the last run = %+v, want its failures all partial", d)
	}
	if d := day(byName["db-01"], ago(24)); d.Failed < 1 || d.Partial != 0 {
		t.Errorf("db-01 day of the last run = %+v, want a failure, not partial", d)
	}
	var total int64
	for _, d := range byName["db-01"].Days {
		total += d.Succeeded + d.Failed
	}
	if total != 3 {
		t.Errorf("db-01 counts %d backups over its days, want 3", total)
	}
}

func TestMaintenanceOverdue(t *testing.T) {
	now := time.Now().UTC()
	ago := func(h int) *time.Time { at := now.Add(-time.Duration(h) * time.Hour); return &at }
	created := now.Add(-100 * time.Hour)
	for _, tc := range []struct {
		name string
		m    MaintenanceHealth
		want bool
	}{
		{"succeeded within the limit", MaintenanceHealth{LastSuccessAt: ago(10), StaleLimit: 48 * time.Hour}, false},
		{"no success within the limit", MaintenanceHealth{LastSuccessAt: ago(49), StaleLimit: 48 * time.Hour}, true},
		{"never succeeded since created long ago", MaintenanceHealth{StaleLimit: 48 * time.Hour}, true},
		{"unwatched schedule", MaintenanceHealth{LastSuccessAt: ago(1000)}, false},
		{"reported overdue, nothing since", MaintenanceHealth{LastSuccessAt: ago(5), StaleLimit: 48 * time.Hour, StaleSince: ago(1)}, true},
		{"reported overdue, succeeded since", MaintenanceHealth{LastSuccessAt: ago(1), StaleLimit: 48 * time.Hour, StaleSince: ago(2)}, false},
	} {
		if got := maintenanceOverdue(&tc.m, created, now); got != tc.want {
			t.Errorf("%s: maintenanceOverdue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestExpectedSince(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	enabled := created.AddDate(0, 6, 0)
	if got := expectedSince(created, nil); !got.Equal(created) {
		t.Errorf("without a restart = %v, want the creation", got)
	}
	// A check turned on for an old destination is not overdue at once.
	since := expectedSince(created, &enabled)
	m := &MaintenanceHealth{StaleLimit: 48 * time.Hour}
	if maintenanceOverdue(m, since, enabled.Add(time.Hour)) {
		t.Error("overdue an hour after it was turned on")
	}
	if !maintenanceOverdue(m, since, enabled.Add(49*time.Hour)) {
		t.Error("not overdue past its limit after it was turned on")
	}
}

// TestGetHealthReportsOverdueMaintenance: a destination whose retention has
// not run within its limit is stale, and so is the machine that runs its
// maintenance, even with healthy backups; a recent check keeps a destination
// healthy; maintenance that is not on schedule is not judged.
func TestGetHealthReportsOverdueMaintenance(t *testing.T) {
	gdb := newTestDB(t)
	repo := NewDashboardRepository(gdb)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	hourAgo := now.Add(-time.Hour)

	maint := &db.Agent{Name: "maint", Status: "online"}
	other := &db.Agent{Name: "other", Status: "online"}
	for _, a := range []*db.Agent{maint, other} {
		if err := gdb.Create(a).Error; err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}
	mkDest := func(name string, mutate func(*db.Destination)) *db.Destination {
		t.Helper()
		d := &db.Destination{Name: name, Type: "local", Config: "{}", Enabled: true, RetentionAgentID: &maint.ID}
		d.CreatedAt = now.Add(-30 * 24 * time.Hour)
		mutate(d)
		if err := gdb.Create(d).Error; err != nil {
			t.Fatalf("create destination: %v", err)
		}
		return d
	}
	// Daily retention, alerts off (the dashboard still judges it), never ran.
	overdue := mkDest("offsite", func(d *db.Destination) {
		d.RetentionEnabled, d.RetentionSchedule, d.RetentionStaleAfterHours = true, "0 3 * * *", db.StaleOff
	})
	// Daily check that succeeded an hour ago.
	checked := mkDest("nas", func(d *db.Destination) {
		d.CheckEnabled, d.CheckSchedule, d.CheckStaleAfterHours = true, "0 4 * * *", db.StaleAuto
	})
	// Nothing on schedule: not part of the destination health.
	mkDest("plain", func(*db.Destination) {})

	j := &db.Job{AgentID: maint.ID, Type: "check", Status: "succeeded", StartedAt: &hourAgo, EndedAt: &hourAgo}
	if err := gdb.Create(j).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := gdb.Create(&db.JobDestination{JobID: j.ID, DestinationID: checked.ID, Status: "succeeded", EndedAt: &hourAgo}).Error; err != nil {
		t.Fatalf("create job destination: %v", err)
	}

	// The maintenance machine has a healthy policy of its own.
	p := &db.Policy{Name: "home", AgentID: maint.ID, Schedule: "0 1 * * *", Enabled: true, Sources: `["/home"]`}
	p.CreatedAt = now.Add(-72 * time.Hour)
	if err := gdb.Create(p).Error; err != nil {
		t.Fatalf("create policy: %v", err)
	}
	b := &db.Job{PolicyID: &p.ID, AgentID: maint.ID, Type: "backup", Status: "succeeded", StartedAt: &hourAgo, EndedAt: &hourAgo}
	b.CreatedAt = hourAgo
	if err := gdb.Create(b).Error; err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if err := gdb.Create(&db.JobDestination{JobID: b.ID, DestinationID: checked.ID, Status: "succeeded", EndedAt: &hourAgo}).Error; err != nil {
		t.Fatalf("create job destination: %v", err)
	}

	h, err := repo.GetHealth(ctx, now, time.UTC)
	if err != nil {
		t.Fatalf("GetHealth: %v", err)
	}

	if len(h.Destinations) != 2 {
		t.Fatalf("got %d destinations, want the two with maintenance on schedule: %+v", len(h.Destinations), h.Destinations)
	}
	first, second := h.Destinations[0], h.Destinations[1]
	if first.DestinationID != overdue.ID || first.Health != HealthStale || first.Retention == nil || !first.Retention.Overdue ||
		first.Retention.StaleLimit != 48*time.Hour || first.Check != nil {
		t.Errorf("first destination = %+v, want offsite stale with overdue retention (48 h) and no check", first)
	}
	if second.DestinationID != checked.ID || second.Health != HealthHealthy || second.Check == nil || second.Check.Overdue ||
		second.Check.LastSuccessAt == nil || second.Retention != nil {
		t.Errorf("second destination = %+v, want nas healthy with a recent check", second)
	}

	byName := map[string]MachineHealth{}
	for _, m := range h.Machines {
		byName[m.Name] = m
	}
	m := byName["maint"]
	if m.Health != HealthStale || len(m.OverdueMaintenance) != 1 {
		t.Fatalf("maint = %+v, want stale with one overdue maintenance", m)
	}
	if o := m.OverdueMaintenance[0]; o.DestinationID != overdue.ID || o.Name != "offsite" || o.Kind != db.StaleKindRetention || o.LastSuccessAt != nil {
		t.Errorf("overdue maintenance = %+v, want offsite retention, never succeeded", o)
	}
	if len(m.Policies) != 1 || m.Policies[0].Health != HealthHealthy {
		t.Errorf("maint policies = %+v, want the healthy policy unchanged", m.Policies)
	}
	if o := byName["other"]; o.Health != HealthIdle || len(o.OverdueMaintenance) != 0 {
		t.Errorf("other = %+v, want idle and no overdue maintenance", o)
	}
	if h.Machines[0].Name != "maint" {
		t.Errorf("machines start with %q, want the stale maint first", h.Machines[0].Name)
	}
}
