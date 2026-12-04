package db

import (
	"bytes"
	"database/sql"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// TestSQLiteMigration_ServerSelfBackup and its PostgreSQL twin check 000061:
// it drops only the snapshot records a self-backup job created, matched by the
// exact job type, and never a snapshot of another job or an imported one,
// whatever its tags; it adds users.two_factor_disabled_at; and its down
// migration removes both new columns.
func TestSQLiteMigration_ServerSelfBackup(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/selfbackup.db",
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
	checkMigration61(t, gdb, newSQLiteMigrator(t, sqlDB))
}

func TestPostgresMigration_ServerSelfBackup(t *testing.T) {
	dsn := os.Getenv("ARKEEP_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ARKEEP_TEST_POSTGRES_DSN is not set")
	}
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	// A schema of its own, so the test neither sees nor leaves tables in the
	// database it is given.
	schema := "m61_" + uuid.NewString()[:8]
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = admin.Close() }()
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") })

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("ARKEEP_TEST_POSTGRES_DSN must be a URL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	gdb, err := New(Config{Driver: "postgres", DSN: u.String(), Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	src, err := iofs.New(overlayFS{migrationsFS, "postgres"}, "migrations")
	if err != nil {
		t.Fatalf("iofs.New: %v", err)
	}
	drv, err := migratepg.WithInstance(sqlDB, &migratepg.Config{})
	if err != nil {
		t.Fatalf("migrate driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "postgres", drv)
	if err != nil {
		t.Fatalf("migrate.NewWithInstance: %v", err)
	}
	checkMigration61(t, gdb, m)
}

func checkMigration61(t *testing.T, gdb *gorm.DB, m *migrate.Migrate) {
	t.Helper()
	if err := m.Migrate(48); err != nil {
		t.Fatalf("down to 000048: %v", err)
	}
	if gdb.Migrator().HasColumn(&Agent{}, "server_backup_available") || gdb.Migrator().HasColumn(&User{}, "two_factor_disabled_at") {
		t.Fatal("the down migration kept a column of 000061")
	}

	agent := &Agent{Name: "agent", Status: "online"}
	if err := gdb.Omit("ServerBackupAvailable").Create(agent).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}
	dest := &Destination{Name: "d", Type: "local", Config: `{"path":"/r"}`, Enabled: true}
	if err := gdb.Create(dest).Error; err != nil {
		t.Fatalf("create destination: %v", err)
	}
	job := func(typ string) *uuid.UUID {
		j := &Job{AgentID: agent.ID, Type: typ, Status: "succeeded"}
		if err := gdb.Create(j).Error; err != nil {
			t.Fatalf("create %s job: %v", typ, err)
		}
		return &j.ID
	}
	selfJob, backupJob, upperJob := job("server_backup"), job("backup"), job("SERVER_BACKUP")

	snaps := map[string]struct {
		jobID *uuid.UUID
		tags  string
		keep  bool
	}{
		"self-backup job":            {selfJob, `["arkeep:server-self-backup"]`, false},
		"self-backup job, old tag":   {selfJob, `["arkeep-server"]`, false},
		"backup job, old tag":        {backupJob, `["arkeep-server"]`, true},
		"backup job, namespaced tag": {backupJob, `["arkeep:server-self-backup"]`, true},
		"job type in other case":     {upperJob, `[]`, true},
		"imported, old tag":          {nil, `["arkeep-server"]`, true},
		"imported, similar tag":      {nil, `["Arkeep-Server","arkeep-server-2"]`, true},
		"imported, namespaced tag":   {nil, `["arkeep:server-self-backup"]`, true},
		"imported, no tag":           {nil, `[]`, true},
	}
	ids := map[string]uuid.UUID{}
	for name, s := range snaps {
		snap := &Snapshot{DestinationID: dest.ID, JobID: s.jobID, SnapshotID: name, Tags: s.tags, SnapshotAt: time.Now().UTC()}
		if err := gdb.Create(snap).Error; err != nil {
			t.Fatalf("create snapshot %q: %v", name, err)
		}
		ids[name] = snap.ID
	}

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	for name, s := range snaps {
		var n int64
		if err := gdb.Model(&Snapshot{}).Where("id = ?", ids[name]).Count(&n).Error; err != nil {
			t.Fatalf("count %q: %v", name, err)
		}
		if got := n == 1; got != s.keep {
			t.Errorf("snapshot %q kept = %v, want %v", name, got, s.keep)
		}
	}

	// The new column takes a value and reads back.
	now := time.Now().UTC().Truncate(time.Second)
	user := &User{Email: "u@test.local", DisplayName: "U", Role: "admin", IsActive: true, TwoFactorDisabledAt: &now}
	if err := gdb.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	var got User
	if err := gdb.First(&got, "id = ?", user.ID).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}
	if got.TwoFactorDisabledAt == nil || !got.TwoFactorDisabledAt.Equal(now) {
		t.Errorf("two_factor_disabled_at = %v, want %v", got.TwoFactorDisabledAt, now)
	}

	if err := m.Migrate(48); err != nil {
		t.Fatalf("down again: %v", err)
	}
	if gdb.Migrator().HasColumn(&Agent{}, "server_backup_available") || gdb.Migrator().HasColumn(&User{}, "two_factor_disabled_at") {
		t.Errorf("the down migration kept a column of 000061 (agents: %v, users: %v)",
			gdb.Migrator().HasColumn(&Agent{}, "server_backup_available"), gdb.Migrator().HasColumn(&User{}, "two_factor_disabled_at"))
	}
}
