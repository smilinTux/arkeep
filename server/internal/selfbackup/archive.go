package selfbackup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// Names inside the archive. Everything sits under one top-level directory so
// that extracting it never scatters files into the current directory.
const (
	// ArchiveFilename is the name the archive is stored under in the restic
	// snapshot (restic backup --stdin-filename): `restic dump latest
	// /arkeep-server.tar` reads it back.
	ArchiveFilename = "arkeep-server.tar"
	// SnapshotTag marks every self-backup snapshot, so they can be listed
	// without Arkeep: `restic snapshots --tag arkeep-server`.
	SnapshotTag = "arkeep-server"

	archiveRoot      = "arkeep-server"
	manifestName     = archiveRoot + "/MANIFEST.json"
	sqliteDumpName   = archiveRoot + "/arkeep.db"
	postgresDumpName = archiveRoot + "/arkeep.pgdump"
	dataDirName      = archiveRoot + "/data"
)

// Drivers, as passed to --db-driver.
const (
	DriverSQLite   = "sqlite"
	DriverPostgres = "postgres"
)

// ErrPgDumpMissing is returned for a PostgreSQL database when pg_dump is not
// on the server's PATH. The settings page reports it instead of failing at
// the first run.
var ErrPgDumpMissing = errors.New("pg_dump is not installed on the server: a PostgreSQL database cannot be dumped")

// Source describes what the archive is made of: the server's own database and
// its data directory (the CA and the server's TLS certificate, and the JWT keys when an
// operator keeps them there rather than in memory).
type Source struct {
	// Driver is the database driver, DriverSQLite or DriverPostgres.
	Driver string
	// DSN is the database DSN, the SQLite file path for SQLite.
	DSN string
	// DB is the open database. SQLite is copied through it with VACUUM INTO,
	// which gives a consistent copy while the server keeps writing.
	DB *gorm.DB
	// DataDir is the server's --data-dir. Empty leaves it out of the archive.
	DataDir string
	// Version is the server version, recorded in the manifest.
	Version string
	// TempDir is where the dump is written before it is streamed. Empty uses
	// os.TempDir.
	TempDir string
}

// Manifest is the first file of the archive. It says what the archive holds
// and how to put it back; the recovery kit and the docs refer to it.
type Manifest struct {
	Format        int       `json:"format"`
	CreatedAt     time.Time `json:"created_at"`
	ServerVersion string    `json:"server_version"`
	Driver        string    `json:"driver"`
	Database      string    `json:"database"`
	DataDir       string    `json:"data_dir,omitempty"`
	Restore       []string  `json:"restore"`
}

// manifestFormat is bumped when the archive layout changes.
const manifestFormat = 1

// Supported reports whether the self-backup can dump the database of driver:
// always for SQLite, and for PostgreSQL only when pg_dump is installed.
func Supported(driver string) error {
	switch driver {
	case DriverSQLite, "":
		return nil
	case DriverPostgres:
		if _, err := exec.LookPath("pg_dump"); err != nil {
			return ErrPgDumpMissing
		}
		return nil
	default:
		return fmt.Errorf("unsupported database driver %q", driver)
	}
}

// WriteArchive writes the server's self-backup to w as a tar archive: a
// manifest, a consistent dump of the database, and the regular files of the
// data directory. The dump is first written to a private temporary file
// (tar needs each entry's size up front) which is removed before returning.
func WriteArchive(ctx context.Context, w io.Writer, src Source) error {
	tmp, err := os.MkdirTemp(src.TempDir, "arkeep-selfbackup-")
	if err != nil {
		return fmt.Errorf("selfbackup: create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	driver := src.Driver
	if driver == "" {
		driver = DriverSQLite
	}
	var dumpPath, dumpName string
	switch driver {
	case DriverSQLite:
		dumpPath, dumpName = filepath.Join(tmp, "arkeep.db"), sqliteDumpName
		if err := dumpSQLite(ctx, src.DB, dumpPath); err != nil {
			return err
		}
	case DriverPostgres:
		dumpPath, dumpName = filepath.Join(tmp, "arkeep.pgdump"), postgresDumpName
		if err := dumpPostgres(ctx, src.DSN, dumpPath); err != nil {
			return err
		}
	default:
		return fmt.Errorf("selfbackup: unsupported database driver %q", driver)
	}

	tw := tar.NewWriter(w)
	m := Manifest{
		Format:        manifestFormat,
		CreatedAt:     time.Now().UTC().Truncate(time.Second),
		ServerVersion: src.Version,
		Driver:        driver,
		Database:      dumpName,
		Restore:       restoreSteps(driver),
	}
	if src.DataDir != "" {
		m.DataDir = dataDirName
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("selfbackup: encode manifest: %w", err)
	}
	if err := writeBytes(tw, manifestName, append(manifest, '\n'), m.CreatedAt); err != nil {
		return err
	}
	if err := writeFile(tw, dumpName, dumpPath); err != nil {
		return err
	}
	if src.DataDir != "" {
		if err := writeDataDir(ctx, tw, src.DataDir, skipList(driver, src.DSN)); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("selfbackup: finish archive: %w", err)
	}
	return nil
}

// restoreSteps is the short restore recipe written into the manifest.
func restoreSteps(driver string) []string {
	steps := []string{
		"Stop the server and keep ARKEEP_SECRET_KEY from the recovery kit at hand.",
		"Copy " + dataDirName + "/ to the server's --data-dir.",
	}
	if driver == DriverPostgres {
		steps = append(steps, "Restore "+postgresDumpName+" into an empty database: pg_restore --no-owner --dbname <database> "+postgresDumpName)
	} else {
		steps = append(steps, "Copy "+sqliteDumpName+" to the server's --db-dsn path.")
	}
	return append(steps, "Start the server with the same ARKEEP_SECRET_KEY: agents reconnect with their existing certificates.")
}

// dumpSQLite writes a consistent copy of the open SQLite database to path.
// VACUUM INTO runs inside one read transaction, so concurrent writes neither
// block it nor end up half applied in the copy.
func dumpSQLite(ctx context.Context, gdb *gorm.DB, path string) error {
	if gdb == nil {
		return errors.New("selfbackup: no database handle")
	}
	if err := gdb.WithContext(ctx).Exec("VACUUM INTO ?", path).Error; err != nil {
		return fmt.Errorf("selfbackup: copy the SQLite database: %w", err)
	}
	return os.Chmod(path, 0o600)
}

// dumpPostgres runs pg_dump in custom format into path. The password travels
// in PGPASSWORD, never on the command line where other users of the host
// could read it.
func dumpPostgres(ctx context.Context, dsn, path string) error {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		return ErrPgDumpMissing
	}
	conn, password, err := splitPostgresPassword(dsn)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--format=custom", "--no-owner", "--no-privileges",
		"--file="+path, "--dbname="+conn)
	cmd.Env = os.Environ()
	if password != "" {
		cmd.Env = append(cmd.Env, "PGPASSWORD="+password)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("selfbackup: pg_dump failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.Chmod(path, 0o600)
}

// kvPassword matches the password of a key=value PostgreSQL DSN, quoted or not.
// The whitespace after it goes too, so the remaining options stay separated
// by one space.
var kvPassword = regexp.MustCompile(`(?i)(^|\s)password\s*=\s*('(?:[^'\\]|\\.)*'|\S+)\s*`)

// splitPostgresPassword returns dsn without its password, and the password.
// Both the URL form and the key=value form are accepted.
func splitPostgresPassword(dsn string) (conn, password string, err error) {
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "", "", fmt.Errorf("selfbackup: parse the PostgreSQL DSN: %w", err)
	}
	password = cfg.Password
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", "", fmt.Errorf("selfbackup: parse the PostgreSQL DSN: %w", err)
		}
		if u.User != nil {
			u.User = url.User(u.User.Username())
		}
		q := u.Query()
		q.Del("password")
		u.RawQuery = q.Encode()
		return u.String(), password, nil
	}
	return strings.TrimSpace(kvPassword.ReplaceAllString(dsn, "$1")), password, nil
}

// skipList returns the data directory entries that are not copied: the SQLite
// database itself and its journal files when the DSN points inside the data
// directory. The database is in the archive already, as a consistent copy.
func skipList(driver, dsn string) func(path string) bool {
	if driver == DriverPostgres || dsn == "" {
		return func(string) bool { return false }
	}
	file := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(file, '?'); i >= 0 {
		file = file[:i]
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return func(string) bool { return false }
	}
	return func(path string) bool {
		p, err := filepath.Abs(path)
		if err != nil {
			return false
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if p == abs+suffix {
				return true
			}
		}
		return false
	}
}

// writeDataDir adds the regular files of dir under dataDirName. Symlinks,
// sockets and other special files are left out.
func writeDataDir(ctx context.Context, tw *tar.Writer, dir string, skip func(string) bool) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("selfbackup: read the data directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("selfbackup: the data directory %s is not a directory", dir)
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("selfbackup: read the data directory: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() || skip(path) {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		return writeFile(tw, dataDirName+"/"+filepath.ToSlash(rel), path)
	})
}

// writeFile adds the file at path to the archive as name, with mode 0600.
func writeFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("selfbackup: open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }() // read only: a close error is non-actionable
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("selfbackup: stat %s: %w", name, err)
	}
	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     info.Size(),
		Mode:     0o600,
		ModTime:  info.ModTime().UTC(),
	}); err != nil {
		return fmt.Errorf("selfbackup: write %s: %w", name, err)
	}
	if _, err := io.CopyN(tw, f, info.Size()); err != nil {
		return fmt.Errorf("selfbackup: write %s: %w", name, err)
	}
	return nil
}

func writeBytes(tw *tar.Writer, name string, b []byte, modTime time.Time) error {
	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Size:     int64(len(b)),
		Mode:     0o600,
		ModTime:  modTime,
	}); err != nil {
		return fmt.Errorf("selfbackup: write %s: %w", name, err)
	}
	if _, err := tw.Write(b); err != nil {
		return fmt.Errorf("selfbackup: write %s: %w", name, err)
	}
	return nil
}
