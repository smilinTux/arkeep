package db

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"go.uber.org/zap"
)

// The schema changes of this fork that are not upstream live in
// migrations_sk/, numbered on their own and recorded in their own table, so
// that migrations/ is always upstream's and a new upstream migration never
// collides with one of ours. They run after upstream's.
//
// When upstream adopts one of these features, its migration there adds columns
// a fork database already has. The merge that brings it in must then record
// that upstream migration as applied on such databases, and ours as applied on
// every other one: see adoptUpstreamRollingCheck and skipForkRollingCheck. Our
// files stay as they are, since released databases count them.

//go:embed migrations_sk
var forkMigrationsFS embed.FS

const (
	forkMigrationsTable = "schema_migrations_sk"

	// The fork releases sk/develop to sk/release-6 kept their migrations in
	// upstream's sequence. linearForkVersion is where the last of them ended:
	// upstream's migrations up to linearUpstreamVersion, in another order, and
	// ours up to linearForkMigrations.
	linearForkVersion     = 61
	linearUpstreamVersion = 54
	linearForkMigrations  = 6

	// The migrations that add the rolling check: ours, and the one of
	// upstream that took it over and added destinations.repo_epoch.
	forkRollingCheck     = 2
	upstreamRollingCheck = 55
)

// forkColumns are the columns of the fork migrations. A missing one means the
// recorded version is wrong, or that an upstream migration rebuilt the table
// without them (SQLite changes a CHECK constraint that way).
var forkColumns = [][2]string{
	{"destinations", "retention_within"},
	{"destinations", "last_prune_job_id"},
	{"agents", "retention_options_available"},
	{"destinations", "last_full_coverage_at"},
	{"destinations", "external_prune_expected"},
	{"destinations", "probe_results"},
	{"destination_size_samples", "sampled_at"},
	{"agents", "server_backup_available"},
	{"users", "two_factor_disabled_at"},
}

// newForkMigrator returns the migrator of migrations_sk.
func newForkMigrator(sqlDB *sql.DB, driver string) (*migrate.Migrate, error) {
	src, err := iofs.New(forkMigrationsFS, "migrations_sk")
	if err != nil {
		return nil, fmt.Errorf("failed to create fork migration source: %w", err)
	}
	if driver == "postgres" {
		drv, err := migratepg.WithInstance(sqlDB, &migratepg.Config{MigrationsTable: forkMigrationsTable})
		if err != nil {
			return nil, fmt.Errorf("failed to create postgres fork migrate driver: %w", err)
		}
		return migrate.NewWithInstance("iofs", src, "postgres", drv)
	}
	drv, err := migratesqlite.WithInstance(sqlDB, &migratesqlite.Config{MigrationsTable: forkMigrationsTable, NoTxWrap: true})
	if err != nil {
		return nil, fmt.Errorf("failed to create sqlite fork migrate driver: %w", err)
	}
	return migrate.NewWithInstance("iofs", src, "sqlite", drv)
}

// runForkMigrations applies the pending fork migrations and checks that their
// columns are there.
func runForkMigrations(sqlDB *sql.DB, driver string) error {
	m, err := newForkMigrator(sqlDB, driver)
	if err != nil {
		return err
	}
	if err := skipForkRollingCheck(m, sqlDB, driver); err != nil {
		return fmt.Errorf("failed to skip fork migration %d: %w", forkRollingCheck, err)
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("failed to apply fork migrations: %w", err)
	}
	return requireForkColumns(sqlDB, driver)
}

// requireForkColumns refuses a database without the columns of the fork
// migrations: the server would only fail later, on the first query, with a
// bare SQL error.
func requireForkColumns(q queryer, driver string) error {
	for _, c := range forkColumns {
		ok, err := hasColumn(q, driver, c[0], c[1])
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the database has no column %s.%s although %s records the migration that adds it: "+
				"restore a backup taken before the last upgrade", c[0], c[1], forkMigrationsTable)
		}
	}
	return nil
}

// bridgeLinearForkDatabase converts a database written by a fork release up to
// sk/release-6, whose schema_migrations counts upstream's and our migrations
// in one sequence, to the two sequences used now. The schema is the same but
// for the *_stale_watched_from columns upstream added to 000051 when it merged
// the overdue alerts. Everything happens in one transaction, and a database
// that is not at the last of those releases is refused untouched.
func bridgeLinearForkDatabase(sqlDB *sql.DB, driver string, log *zap.Logger) error {
	split, err := hasColumn(sqlDB, driver, forkMigrationsTable, "version")
	if err != nil || split {
		return err
	}
	ours, err := hasColumn(sqlDB, driver, "destinations", "retention_within")
	if err != nil || !ours {
		return err // a new database, or one of upstream
	}

	tx, err := sqlDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		version int
		dirty   bool
	)
	if err := tx.QueryRow("SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if version != linearForkVersion || dirty {
		return fmt.Errorf("the database is at version %d (dirty: %t), only a clean version %d can be converted: "+
			"start it once with sk/release-6 first", version, dirty, linearForkVersion)
	}
	if err := requireForkColumns(tx, driver); err != nil {
		return err
	}

	// The columns golang-migrate gives its table on each database.
	bookkeeping := "(version uint64, dirty bool)"
	if driver == "postgres" {
		bookkeeping = "(version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)"
	}
	statements := []string{
		"ALTER TABLE policies ADD COLUMN stale_watched_from TIMESTAMP",
		"ALTER TABLE destinations ADD COLUMN retention_stale_watched_from TIMESTAMP",
		"ALTER TABLE destinations ADD COLUMN check_stale_watched_from TIMESTAMP",
		fmt.Sprintf("UPDATE schema_migrations SET version = %d", linearUpstreamVersion),
		"CREATE TABLE " + forkMigrationsTable + " " + bookkeeping,
		fmt.Sprintf("INSERT INTO %s (version, dirty) VALUES (%d, false)", forkMigrationsTable, linearForkMigrations),
	}
	for _, s := range statements {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Info("converted the database of an earlier fork release",
		zap.Int("from_version", linearForkVersion),
		zap.Int("upstream_version", linearUpstreamVersion),
		zap.Int("fork_version", linearForkMigrations))
	return nil
}

// adoptUpstreamRollingCheck brings a database of sk/release-7 or sk/release-8 to
// upstream migration 000055. Our migration 000002 already added its columns but
// for repo_epoch, so only that one is added, and 000055 is recorded as applied.
// It does nothing on any other database.
func adoptUpstreamRollingCheck(sqlDB *sql.DB, driver string, log *zap.Logger) error {
	ours, err := hasColumn(sqlDB, driver, "destinations", "check_rolling_parts")
	if err != nil || !ours {
		return err
	}
	adopted, err := hasColumn(sqlDB, driver, "destinations", "repo_epoch")
	if err != nil || adopted {
		return err
	}

	tx, err := sqlDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		version int
		dirty   bool
	)
	if err := tx.QueryRow("SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if dirty {
		return nil // migrate.Up refuses it, naming the version
	}
	if version != upstreamRollingCheck-1 {
		return fmt.Errorf("the database has the rolling check but is at version %d instead of %d: "+
			"restore a backup taken before the last upgrade", version, upstreamRollingCheck-1)
	}
	for _, s := range []string{
		"ALTER TABLE destinations ADD COLUMN repo_epoch INTEGER NOT NULL DEFAULT 0",
		fmt.Sprintf("UPDATE schema_migrations SET version = %d", upstreamRollingCheck),
	} {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Info("the rolling check of this database now follows upstream",
		zap.Int("upstream_version", upstreamRollingCheck))
	return nil
}

// skipForkRollingCheck records our migration 000002 as applied on a database
// that has its columns from upstream migration 000055: a new one, or one that
// was upstream's until now.
func skipForkRollingCheck(m *migrate.Migrate, sqlDB *sql.DB, driver string) error {
	version, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return err
	}
	if dirty || version >= forkRollingCheck {
		return nil
	}
	has, err := hasColumn(sqlDB, driver, "destinations", "check_rolling_parts")
	if err != nil || !has {
		return err
	}
	if err := m.Migrate(forkRollingCheck - 1); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return m.Force(forkRollingCheck)
}

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// hasColumn reports whether table has column; false when there is no such table.
func hasColumn(q queryer, driver, table, column string) (bool, error) {
	query := "SELECT count(*) FROM pragma_table_info(?) WHERE name = ?"
	if driver == "postgres" {
		query = "SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2"
	}
	var n int
	if err := q.QueryRow(query, table, column).Scan(&n); err != nil {
		return false, fmt.Errorf("look up %s.%s: %w", table, column, err)
	}
	return n > 0, nil
}
