package db

import (
	"bytes"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"go.uber.org/zap"
	gormlogger "gorm.io/gorm/logger"
)

// forkDestinationColumns, forkSnapshotColumns and forkAgentColumns are the columns of the fork
// migrations: a test that creates a row at an older fork version omits them.
var (
	forkDestinationColumns = append([]string{
		"check_rolling_parts", "check_rolling_next", "last_full_coverage_at",
		"snapshots_listed_at", "external_removal_at", "external_prune_expected",
		"probe_results",
	}, retentionOptionsColumns...)
	forkSnapshotColumns = []string{"unusual", "unusual_accepted_at", "pinned_at", "pinned_by", "pin_note"}
	forkAgentColumns    = []string{"retention_options_available", "server_backup_available", "snapshot_pins_available"}
)

func newForkSQLiteMigrator(t *testing.T, sqlDB *sql.DB) *migrate.Migrate {
	t.Helper()
	m, err := newForkMigrator(sqlDB, "sqlite")
	if err != nil {
		t.Fatalf("newForkMigrator: %v", err)
	}
	return m
}

func openSQLite(t *testing.T, path string) (*sql.DB, error) {
	t.Helper()
	gdb, err := New(Config{Driver: "sqlite", DSN: "file:" + path, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		return nil, err
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, nil
}

// linearForkStatements turn a new database into one sk/release-6 left.
var linearForkStatements = []string{
	"ALTER TABLE policies DROP COLUMN stale_watched_from",
	"ALTER TABLE destinations DROP COLUMN retention_stale_watched_from",
	"ALTER TABLE destinations DROP COLUMN check_stale_watched_from",
	"ALTER TABLE snapshots DROP COLUMN unusual",
	"ALTER TABLE snapshots DROP COLUMN unusual_accepted_at",
	"ALTER TABLE snapshots DROP COLUMN pinned_at",
	"ALTER TABLE snapshots DROP COLUMN pinned_by",
	"ALTER TABLE snapshots DROP COLUMN pin_note",
	"ALTER TABLE agents DROP COLUMN snapshot_pins_available",
	"ALTER TABLE destinations DROP COLUMN repo_epoch",
	"ALTER TABLE policies DROP COLUMN restore_test_mode",
	"ALTER TABLE policies DROP COLUMN restore_test_schedule",
	"ALTER TABLE policies DROP COLUMN restore_test_max_bytes",
	"ALTER TABLE policies DROP COLUMN restore_test_healthcheck_url",
	"ALTER TABLE policy_destinations DROP COLUMN last_restore_test_at",
	"ALTER TABLE policy_destinations DROP COLUMN last_restore_test_status",
	"ALTER TABLE policy_destinations DROP COLUMN last_restore_test_job_id",
	"ALTER TABLE policy_destinations DROP COLUMN last_restore_test_passed_at",
	"ALTER TABLE job_destinations DROP COLUMN restore_test_status",
	"ALTER TABLE job_destinations DROP COLUMN restore_test_files",
	"ALTER TABLE job_destinations DROP COLUMN restore_test_bytes",
	"ALTER TABLE agents DROP COLUMN restore_test_available",
	"DROP TABLE schema_migrations_sk",
	"UPDATE schema_migrations SET version = 61",
	`INSERT INTO destinations (id, name, type, config, enabled, retention_within, created_at, updated_at)
		VALUES ('00000000-0000-0000-0000-000000000061', 'nas', 'local', '{}', true, '30d', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
}

// linearForkDatabase writes a database as sk/release-6 left it: one sequence
// at 61, no table for the fork's, and no *_stale_watched_from columns.
func linearForkDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "linear.db")
	sqlDB, err := openSQLite(t, path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, s := range linearForkStatements {
		if _, err := sqlDB.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkBridged(t *testing.T, sqlDB *sql.DB, driver string) {
	t.Helper()
	for table, want := range map[string]int{"schema_migrations": linearUpstreamVersion, forkMigrationsTable: linearForkMigrations} {
		var version, rows int
		var dirty bool
		if err := sqlDB.QueryRow("SELECT version, dirty, (SELECT count(*) FROM "+table+") FROM "+table).Scan(&version, &dirty, &rows); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if version < want || dirty || rows != 1 {
			t.Errorf("%s = (%d, dirty %t, %d rows), want at least %d, clean, 1 row", table, version, dirty, rows, want)
		}
	}
	for _, c := range [][2]string{{"policies", "stale_watched_from"}, {"destinations", "retention_stale_watched_from"}, {"destinations", "check_stale_watched_from"}} {
		if ok, err := hasColumn(sqlDB, driver, c[0], c[1]); err != nil || !ok {
			t.Errorf("%s.%s after the conversion: %t, %v", c[0], c[1], ok, err)
		}
	}
}

// TestBridgeLinearForkDatabase checks that a database of sk/release-6 is
// converted to upstream's sequence plus ours, keeps its rows, and opens again.
func TestBridgeLinearForkDatabase(t *testing.T) {
	path := linearForkDatabase(t)
	for range 2 {
		sqlDB, err := openSQLite(t, path)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		checkBridged(t, sqlDB, "sqlite")
		var within string
		if err := sqlDB.QueryRow("SELECT retention_within FROM destinations WHERE name = 'nas'").Scan(&within); err != nil || within != "30d" {
			t.Errorf("destination after the conversion: retention_within %q, %v", within, err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// postgresTestSchema returns the DSN of a new, empty schema of the database
// ARKEEP_TEST_POSTGRES_DSN names, or skips the test.
func postgresTestSchema(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("ARKEEP_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ARKEEP_TEST_POSTGRES_DSN is not set")
	}
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	// A schema of its own, so the test neither sees nor leaves tables in the
	// database it is given.
	schema := "sk_" + uuid.NewString()[:8]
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
	return u.String()
}

// TestBridgeLinearForkDatabase_Postgres converts a PostgreSQL database of
// sk/release-6 and compares its columns with those of a new one.
func TestBridgeLinearForkDatabase_Postgres(t *testing.T) {
	dsn := postgresTestSchema(t)
	open := func() *sql.DB {
		t.Helper()
		gdb, err := New(Config{Driver: "postgres", DSN: dsn, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		sqlDB, err := gdb.DB()
		if err != nil {
			t.Fatalf("sql.DB: %v", err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return sqlDB
	}
	columns := func(sqlDB *sql.DB) string {
		t.Helper()
		var s string
		if err := sqlDB.QueryRow(`SELECT string_agg(table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable, chr(10)
			ORDER BY table_name, column_name) FROM information_schema.columns WHERE table_schema = current_schema()`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	sqlDB := open()
	want := columns(sqlDB)
	for _, s := range linearForkStatements {
		if _, err := sqlDB.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	for range 2 {
		sqlDB = open()
		checkBridged(t, sqlDB, "postgres")
		if got := columns(sqlDB); got != want {
			t.Errorf("columns after the conversion:\n%s\nwant:\n%s", got, want)
		}
	}
}

// TestBridgeRefusesOtherVersions checks that a fork database that is not at
// the last linear version, is dirty or lacks a column is refused untouched.
func TestBridgeRefusesOtherVersions(t *testing.T) {
	for name, change := range map[string]string{
		"older":          "UPDATE schema_migrations SET version = 59",
		"dirty":          "UPDATE schema_migrations SET dirty = 1",
		"missing column": "ALTER TABLE users DROP COLUMN two_factor_disabled_at",
	} {
		t.Run(name, func(t *testing.T) {
			path := linearForkDatabase(t)
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = raw.Close() }()
			if _, err := raw.Exec(change); err != nil {
				t.Fatal(err)
			}
			var before, after int
			if err := raw.QueryRow("SELECT version FROM schema_migrations").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if _, err := openSQLite(t, path); err == nil {
				t.Fatal("the database was accepted")
			}
			if err := raw.QueryRow("SELECT version FROM schema_migrations").Scan(&after); err != nil {
				t.Fatal(err)
			}
			if split, err := hasColumn(raw, "sqlite", forkMigrationsTable, "version"); err != nil || split || after != before {
				t.Errorf("a refused database changed: version %d to %d, fork table %t, %v", before, after, split, err)
			}
		})
	}
}

// forkReleaseDatabase writes a SQLite database as a fork release with the two
// sequences left it, by running the migrations it had.
func forkReleaseDatabase(t *testing.T, forkVersion uint) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release.db")
	sqlDB, err := sql.Open("sqlite", withSQLitePragmas("file:"+path))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	defer func() { _ = sqlDB.Close() }()
	if err := newSQLiteMigrator(t, sqlDB).Migrate(upstreamRollingCheck - 1); err != nil {
		t.Fatalf("upstream migrations: %v", err)
	}
	if err := newForkSQLiteMigrator(t, sqlDB).Migrate(forkVersion); err != nil {
		t.Fatalf("fork migrations: %v", err)
	}
	for _, s := range []string{
		`INSERT INTO agents (id, name, hostname, os, arch, version, status, created_at, updated_at)
			VALUES ('00000000-0000-0000-0000-0000000000a1', 'web-01', 'web-01', 'linux', 'amd64', '0.14.0', 'offline', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO destinations (id, name, type, config, enabled, retention_within, check_mode, check_rolling_parts, check_rolling_next,
			last_full_coverage_at, created_at, updated_at)
			VALUES ('00000000-0000-0000-0000-0000000000d1', 'nas', 'local', '{}', true, '30d', 'rolling', 12, 7,
			'2026-12-01 03:00:00+00:00', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO policies (id, name, agent_id, schedule, enabled, sources, repo_password, created_at, updated_at)
			VALUES ('00000000-0000-0000-0000-0000000000b1', 'daily', '00000000-0000-0000-0000-0000000000a1', '0 2 * * *', true, '[]', 'x', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO policy_destinations (id, policy_id, destination_id, priority, created_at, updated_at)
			VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000d1', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
	} {
		if _, err := sqlDB.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	return path
}

// sqliteColumns describes every column of a database, in an order that does not
// depend on when a column was added.
func sqliteColumns(t *testing.T, sqlDB *sql.DB) string {
	t.Helper()
	var s string
	if err := sqlDB.QueryRow(`SELECT group_concat(c, char(10)) FROM (
		SELECT m.name || '.' || p.name || ' ' || p.type || ' ' || p."notnull" || ' ' || coalesce(p.dflt_value, '') AS c
		FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type = 'table' ORDER BY 1)`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestUpgradeForkRelease opens databases of sk/release-7 and sk/release-8, whose
// rolling check came from our migration, and checks that they keep their rows
// and the state of the check, and end with the schema of a new database.
func TestUpgradeForkRelease(t *testing.T) {
	fresh, err := openSQLite(t, filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("a new database: %v", err)
	}
	want := sqliteColumns(t, fresh)
	for name, forkVersion := range map[string]uint{"release 7": 6, "release 8": 8} {
		t.Run(name, func(t *testing.T) {
			path := forkReleaseDatabase(t, forkVersion)
			for range 2 {
				sqlDB, err := openSQLite(t, path)
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				if got := sqliteColumns(t, sqlDB); got != want {
					t.Errorf("columns after the upgrade:\n%s\nwant:\n%s", got, want)
				}
				var (
					mode, within       string
					parts, next, epoch int
					coverage           *time.Time
				)
				if err := sqlDB.QueryRow(`SELECT check_mode, retention_within, check_rolling_parts, check_rolling_next, repo_epoch, last_full_coverage_at
					FROM destinations WHERE name = 'nas'`).Scan(&mode, &within, &parts, &next, &epoch, &coverage); err != nil {
					t.Fatal(err)
				}
				if mode != "rolling" || within != "30d" || parts != 12 || next != 7 || epoch != 0 || coverage == nil || coverage.Month() != time.December {
					t.Errorf("destination after the upgrade: %s, %s, part %d of %d, epoch %d, coverage %v", mode, within, next, parts, epoch, coverage)
				}
				for _, table := range []string{"agents", "policies", "destinations", "policy_destinations"} {
					var n int
					if err := sqlDB.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
						t.Errorf("%s holds %d rows, %v; want 1", table, n, err)
					}
				}
				if err := sqlDB.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestUpgradeUpstreamDatabase opens a database that upstream's own migrations
// wrote: ours are added to it, without the rolling check it already has.
func TestUpgradeUpstreamDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upstream.db")
	raw, err := sql.Open("sqlite", withSQLitePragmas("file:"+path))
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	if err := newSQLiteMigrator(t, raw).Up(); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openSQLite(t, path); err != nil {
		t.Fatalf("New: %v", err)
	}
}

// TestUpgradeRefusesUnknownRollingCheck checks that a database with our rolling
// check at another upstream version is refused untouched.
func TestUpgradeRefusesUnknownRollingCheck(t *testing.T) {
	path := forkReleaseDatabase(t, 6)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec("UPDATE schema_migrations SET version = 53"); err != nil {
		t.Fatal(err)
	}
	if _, err := openSQLite(t, path); err == nil {
		t.Fatal("the database was accepted")
	}
	var version int
	if err := raw.QueryRow("SELECT version FROM schema_migrations").Scan(&version); err != nil || version != 53 {
		t.Errorf("a refused database changed: version %d, %v", version, err)
	}
}

// TestBridgeRealDatabase converts a copy of a real database of an earlier fork
// release, when ARKEEP_TEST_LINEAR_DB names one.
func TestBridgeRealDatabase(t *testing.T) {
	src := os.Getenv("ARKEEP_TEST_LINEAR_DB")
	if src == "" {
		t.Skip("ARKEEP_TEST_LINEAR_DB is not set")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "real.db")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	counts := func(sqlDB *sql.DB) (out [4]int) {
		for i, table := range []string{"agents", "policies", "destinations", "jobs"} {
			if err := sqlDB.QueryRow("SELECT count(*) FROM " + table).Scan(&out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	before := counts(raw)
	_ = raw.Close()
	sqlDB, err := openSQLite(t, path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	checkBridged(t, sqlDB, "sqlite")
	if after := counts(sqlDB); after != before {
		t.Errorf("rows changed: %v to %v", before, after)
	}
	var integrity string
	if err := sqlDB.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || !strings.EqualFold(integrity, "ok") {
		t.Errorf("integrity_check: %q, %v", integrity, err)
	}

	// The schema is that of a new database, whatever the order of the columns.
	fresh, err := openSQLite(t, filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sqliteColumns(t, sqlDB), sqliteColumns(t, fresh); got != want {
		have := strings.Split(got, "\n")
		for _, l := range strings.Split(want, "\n") {
			if !strings.Contains(got, l) {
				t.Errorf("missing or different: %s", l)
			}
		}
		for _, l := range have {
			if !strings.Contains(want, l) {
				t.Errorf("not in a new database: %s", l)
			}
		}
	}
}

// TestForkMigration_RollingCheck checks that sk 000002, which databases up to
// sk/release-8 ran in place of upstream's 000055, leaves existing destinations in their check mode with an unstarted 30-part cycle, and that
// its down migration moves a rolling destination back to a mode older
// versions know before removing the columns.
func TestForkMigration_RollingCheck(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/rolling.db",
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
	m := newForkSQLiteMigrator(t, sqlDB)
	// sk 000001 is the migration right before sk 000002.
	if err := m.Migrate(1); err != nil {
		t.Fatalf("down sk 000002: %v", err)
	}
	for _, c := range []string{"check_rolling_parts", "check_rolling_next", "last_full_coverage_at"} {
		if gdb.Migrator().HasColumn(&Destination{}, c) {
			t.Errorf("down migration kept destinations.%s", c)
		}
	}

	dest := &Destination{Name: "d", Type: "local", Config: `{"path":"/tmp/r"}`, Enabled: true, CheckMode: "full"}
	if err := gdb.Omit(forkDestinationColumns...).Create(dest).Error; err != nil {
		t.Fatalf("create destination: %v", err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var got Destination
	if err := gdb.First(&got, "id = ?", dest.ID).Error; err != nil {
		t.Fatalf("load destination: %v", err)
	}
	if got.CheckMode != "full" || got.CheckRollingParts != 30 || got.CheckRollingNext != 1 || got.LastFullCoverageAt != nil {
		t.Errorf("existing destination after Up: mode %q, parts %d, next %d, coverage %v; want full, 30, 1, nil",
			got.CheckMode, got.CheckRollingParts, got.CheckRollingNext, got.LastFullCoverageAt)
	}

	if err := gdb.Model(&Destination{}).Where("id = ?", dest.ID).Update("check_mode", "rolling").Error; err != nil {
		t.Fatalf("switch to rolling: %v", err)
	}
	if err := m.Migrate(1); err != nil {
		t.Fatalf("down sk 000002 again: %v", err)
	}
	var mode string
	if err := sqlDB.QueryRow("SELECT check_mode FROM destinations WHERE id = ?", dest.ID.String()).Scan(&mode); err != nil {
		t.Fatalf("read check_mode: %v", err)
	}
	if mode != "subset" {
		t.Errorf("check_mode after down = %q, want subset", mode)
	}
}

// TestSQLiteMigration_DestinationProbeResults checks that sk 000004 adds
// destinations.probe_results, empty for existing destinations, and that its
// down migration drops it again.
func TestSQLiteMigration_DestinationProbeResults(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/probe.db",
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
	m := newForkSQLiteMigrator(t, sqlDB)
	// sk 000003 is the migration right before sk 000004.
	if err := m.Migrate(3); err != nil {
		t.Fatalf("down sk 000004: %v", err)
	}
	if gdb.Migrator().HasColumn(&Destination{}, "probe_results") {
		t.Fatal("down migration kept destinations.probe_results")
	}
	dest := &Destination{Name: "dest", Type: "local", Config: `{"path":"/r"}`, Enabled: true}
	if err := gdb.Omit(forkDestinationColumns...).Create(dest).Error; err != nil {
		t.Fatalf("create destination: %v", err)
	}

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var got Destination
	if err := gdb.First(&got, "id = ?", dest.ID).Error; err != nil {
		t.Fatalf("load destination: %v", err)
	}
	if got.ProbeResults != "" {
		t.Errorf("existing destination ProbeResults = %q, want empty", got.ProbeResults)
	}
}

// TestSQLiteMigration_DestinationSizeSamples checks that sk 000005 starts the
// size history of each live destination with a measured size from that size,
// and leaves unmeasured and deleted destinations without one.
func TestSQLiteMigration_DestinationSizeSamples(t *testing.T) {
	if err := InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	gdb, err := New(Config{
		Driver:   "sqlite",
		DSN:      "file:" + t.TempDir() + "/samples.db",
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
	m := newForkSQLiteMigrator(t, sqlDB)
	if err := m.Migrate(4); err != nil {
		t.Fatalf("down sk 000005: %v", err)
	}
	if gdb.Migrator().HasTable(&DestinationSizeSample{}) {
		t.Fatal("down migration kept destination_size_samples")
	}

	measuredAt := time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	dests := map[string]*Destination{}
	for _, name := range []string{"sized", "unsized", "deleted"} {
		d := &Destination{Name: name, Type: "local", Config: `{"path":"/r"}`, Enabled: true}
		if name != "unsized" {
			d.RepoSizeBytes = 4096
			d.RepoSizeUpdatedAt = &measuredAt
		}
		if err := gdb.Omit(forkDestinationColumns...).Create(d).Error; err != nil {
			t.Fatalf("create destination: %v", err)
		}
		dests[name] = d
	}
	if err := gdb.Delete(dests["deleted"]).Error; err != nil {
		t.Fatalf("delete destination: %v", err)
	}

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var samples []DestinationSizeSample
	if err := gdb.Find(&samples).Error; err != nil {
		t.Fatalf("load samples: %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("got %d samples, want 1: %+v", len(samples), samples)
	}
	s := samples[0]
	if s.DestinationID != dests["sized"].ID || s.SizeBytes != 4096 || !s.SampledAt.Equal(measuredAt) {
		t.Errorf("sample = %+v, want the sized destination at 4096 bytes on %v", s, measuredAt)
	}
}
