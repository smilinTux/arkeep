package db

import (
	"bytes"
	"testing"

	"go.uber.org/zap"
	gormlogger "gorm.io/gorm/logger"
)

// retentionOptionsColumns are the destination columns 000055 adds: a test
// that creates a destination at an older schema omits them.
var retentionOptionsColumns = []string{
	"retention_within", "retention_within_hourly", "retention_within_daily", "retention_within_weekly",
	"retention_within_monthly", "retention_within_yearly", "retention_keep_tags",
	"prune_schedule", "prune_max_unused", "last_prune_at", "last_prune_status", "last_prune_job_id",
}

// TestSQLiteMigration_DestinationRetentionOptions checks that 000055 gives
// existing destinations no extra keep rule and no prune schedule, so their
// sweeps forget and prune exactly as before, and existing agents no
// retention options capability until they register again; and that its
// down migration removes the columns again.
func TestSQLiteMigration_DestinationRetentionOptions(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/options.db",
		Logger:   zap.NewNop(),
		LogLevel: gormlogger.Silent,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	m := newSQLiteMigrator(t, sqlDB)
	// 000054 is the migration right before 000055.
	if err := m.Migrate(54); err != nil {
		t.Fatalf("down 000055: %v", err)
	}
	for _, c := range retentionOptionsColumns {
		if gdb.Migrator().HasColumn(&Destination{}, c) {
			t.Errorf("down migration kept destinations.%s", c)
		}
	}
	if gdb.Migrator().HasColumn(&Agent{}, "retention_options_available") {
		t.Error("down migration kept agents.retention_options_available")
	}

	agent := &Agent{Name: "agent"}
	if err := gdb.Omit(agentColumnsAfter48...).Create(agent).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}
	dest := &Destination{Name: "dest", Type: "local", Config: `{"path":"/r"}`, Enabled: true,
		RetentionEnabled: true, RetentionDaily: 7, RetentionSchedule: "0 2 * * *", RetentionAgentID: &agent.ID}
	if err := gdb.Omit(destinationColumnsAfter48...).Create(dest).Error; err != nil {
		t.Fatalf("create destination: %v", err)
	}

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var got Destination
	if err := gdb.First(&got, "id = ?", dest.ID).Error; err != nil {
		t.Fatalf("load destination: %v", err)
	}
	for name, v := range map[string]string{
		"retention_within": got.RetentionWithin, "retention_within_hourly": got.RetentionWithinHourly,
		"retention_within_daily": got.RetentionWithinDaily, "retention_within_weekly": got.RetentionWithinWeekly,
		"retention_within_monthly": got.RetentionWithinMonthly, "retention_within_yearly": got.RetentionWithinYearly,
		"prune_schedule": got.PruneSchedule, "prune_max_unused": got.PruneMaxUnused, "last_prune_status": got.LastPruneStatus,
	} {
		if v != "" {
			t.Errorf("existing destination after Up: %s = %q, want empty", name, v)
		}
	}
	if got.RetentionKeepTags != "[]" || got.LastPruneAt != nil || got.LastPruneJobID != nil {
		t.Errorf("existing destination after Up: keep tags %q, last prune at %v, job %v; want [], nil, nil",
			got.RetentionKeepTags, got.LastPruneAt, got.LastPruneJobID)
	}
	if got.RetentionDaily != 7 || !got.RetentionEnabled || got.RetentionSchedule != "0 2 * * *" {
		t.Errorf("existing retention settings changed: daily %d, enabled %v, schedule %q",
			got.RetentionDaily, got.RetentionEnabled, got.RetentionSchedule)
	}
	var gotAgent Agent
	if err := gdb.First(&gotAgent, "id = ?", agent.ID).Error; err != nil {
		t.Fatalf("load agent: %v", err)
	}
	if gotAgent.RetentionOptionsAvailable {
		t.Error("existing agent reports the retention options capability before registering again")
	}
}
