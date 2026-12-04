package db

import (
	"bytes"
	"database/sql"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"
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

// versionBefore61 is the newest migration below 000061: the test steps down
// to it, so it runs the same on a line that carries more migrations.
func versionBefore61(t *testing.T) uint {
	t.Helper()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	var prev uint
	for _, e := range entries {
		n, ok := strings.CutSuffix(e.Name(), ".up.sql")
		if !ok {
			continue
		}
		v, err := strconv.ParseUint(strings.SplitN(n, "_", 2)[0], 10, 32)
		if err == nil && v < 61 && uint(v) > prev {
			prev = uint(v)
		}
	}
	if prev == 0 {
		t.Fatal("no migration below 000061")
	}
	return prev
}

func checkMigration61(t *testing.T, gdb *gorm.DB, m *migrate.Migrate) {
	t.Helper()
	prev := versionBefore61(t)
	if err := m.Migrate(prev); err != nil {
		t.Fatalf("down to %d: %v", prev, err)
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

	// A database recorded at 61 without the column (an earlier draft of
	// 000061 ran on it) is refused with the fix, not left to fail later.
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatal(err)
	}
	driver := gdb.Dialector.Name()
	if err := requireMigration61Columns(m, sqlDB, driver); err != nil {
		t.Fatalf("complete schema refused: %v", err)
	}
	if _, err := sqlDB.Exec("ALTER TABLE users DROP COLUMN two_factor_disabled_at"); err != nil {
		t.Fatal(err)
	}
	err = requireMigration61Columns(m, sqlDB, driver)
	if err == nil || !strings.Contains(err.Error(), "ALTER TABLE users ADD COLUMN two_factor_disabled_at") {
		t.Fatalf("schema without the column: err = %v, want the fix named", err)
	}
	if _, err := sqlDB.Exec("ALTER TABLE users ADD COLUMN two_factor_disabled_at TIMESTAMP NULL"); err != nil {
		t.Fatal(err)
	}
	if err := requireMigration61Columns(m, sqlDB, driver); err != nil {
		t.Fatalf("schema fixed as the message says, still refused: %v", err)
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

	if err := m.Migrate(prev); err != nil {
		t.Fatalf("down again: %v", err)
	}
	if gdb.Migrator().HasColumn(&Agent{}, "server_backup_available") || gdb.Migrator().HasColumn(&User{}, "two_factor_disabled_at") {
		t.Errorf("the down migration kept a column of 000061 (agents: %v, users: %v)",
			gdb.Migrator().HasColumn(&Agent{}, "server_backup_available"), gdb.Migrator().HasColumn(&User{}, "two_factor_disabled_at"))
	}
}
