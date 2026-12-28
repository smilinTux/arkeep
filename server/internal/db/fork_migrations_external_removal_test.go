package db

import (
	"bytes"
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"go.uber.org/zap"
	gormlogger "gorm.io/gorm/logger"
)

// TestSQLiteMigration_SnapshotDisappearanceAlert checks that sk 000003 adds the
// external removal columns to existing destinations with their defaults (no
// listing yet, no alert, alert on) and that its down migration drops them.
func TestSQLiteMigration_SnapshotDisappearanceAlert(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/external_removal.db",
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
	// Steps rather than version numbers for the version before sk 000003, which
	// depends on what was merged before it.
	m := newForkSQLiteMigrator(t, sqlDB)
	// New already applied every migration: this only matters once later
	// ones exist.
	if err := m.Migrate(3); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("Migrate(3): %v", err)
	}
	if err := m.Steps(-1); err != nil {
		t.Fatalf("down sk 000003: %v", err)
	}
	columns := []string{"snapshots_listed_at", "external_removal_at", "external_prune_expected"}
	for _, c := range columns {
		if gdb.Migrator().HasColumn(&Destination{}, c) {
			t.Fatalf("destinations.%s exists before sk 000003", c)
		}
	}

	if err := gdb.Exec(`INSERT INTO destinations (id, name, type, config, enabled, created_at, updated_at)
		VALUES ('00000000-0000-0000-0000-000000sk 000003', 'nas', 'local', '{}', true, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error; err != nil {
		t.Fatalf("insert destination: %v", err)
	}

	if err := m.Steps(1); err != nil {
		t.Fatalf("up sk 000003: %v", err)
	}
	var got Destination
	if err := gdb.First(&got, "id = ?", "00000000-0000-0000-0000-000000sk 000003").Error; err != nil {
		t.Fatalf("load destination: %v", err)
	}
	if got.SnapshotsListedAt != nil || got.ExternalRemovalAt != nil || got.ExternalPruneExpected {
		t.Errorf("after sk 000003: listed=%v alert=%v expected=%v; want nil, nil, false",
			got.SnapshotsListedAt, got.ExternalRemovalAt, got.ExternalPruneExpected)
	}

	if err := m.Steps(-1); err != nil {
		t.Fatalf("down sk 000003: %v", err)
	}
	for _, c := range columns {
		if gdb.Migrator().HasColumn(&Destination{}, c) {
			t.Errorf("down migration kept destinations.%s", c)
		}
	}
	if err := m.Steps(1); err != nil {
		t.Fatalf("up sk 000003 again: %v", err)
	}
}
