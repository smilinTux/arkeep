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

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// Names inside the archive. Everything sits under one top-level directory so
// that extracting it never scatters files into the current directory.
const (
	// ArchiveFilename is the name the archive is stored under in the restic
	// snapshot (restic backup --stdin-filename). It is a tar archive encrypted
	// with age: `restic dump latest /arkeep-server.tar.age | age -d -i KEYS |
	// tar -x` reads it back.
	ArchiveFilename = "arkeep-server.tar.age"
	// SnapshotTag marks every self-backup snapshot, so they can be listed
	// without Arkeep: `restic snapshots --tag arkeep:server-self-backup`. It
	// is namespaced so that no tag a user picks by hand is mistaken for it:
	// restic forget runs on exactly this tag.
	SnapshotTag = "arkeep:server-self-backup"
	// KeyTagPrefix, followed by the key's fingerprint (Key.Fingerprint),
	// marks which archive key a self-backup snapshot is encrypted to, so the
	// snapshots of a retired or leaked key can be found and forgotten.
	KeyTagPrefix = "arkeep:server-key:"
	// TempDirName is the working directory for the database copy, inside
	// the data directory: it holds a plaintext copy of the database while an
	// archive is written, so it lives next to the data it copies, at mode
	// 0700, and not in a shared /tmp. It is left out of the archive and swept
	// at startup (SweepTemp).
	TempDirName = ".selfbackup-tmp"
	// tempPrefix names each run's directory inside TempDirName.
	tempPrefix = "arkeep-selfbackup-"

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
	// TempDirName inside DataDir, or os.TempDir when there is no DataDir.
	TempDir string
	// Required lists files, relative to DataDir, that must be in the archive:
	// the CA under auto-PKI. A data directory without them fails the backup
	// instead of producing an archive that cannot bring the agents back.
	Required []string
	// AgentIdentityBound is true when agents are authenticated by their
	// certificate (auto-PKI). Without it any holder of the shared agent secret
	// could claim to be the maintenance agent, so the self-backup refuses to
	// run.
	AgentIdentityBound bool
	// Recipient is the age recipient the archive is encrypted to. Set by the
	// service from the newest key of the keyring.
	Recipient *age.X25519Recipient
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
	// Recipient is the age public key the archive was encrypted to.
	Recipient string `json:"recipient"`
	// Entries lists every entry of the archive after the manifest.
	Entries []string `json:"entries"`
	Restore []string `json:"restore"`
}

// manifestFormat is bumped when the archive layout changes. Format 2: the tar
// archive is encrypted with age, has directory entries and keeps file modes.
const manifestFormat = 2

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

// WriteArchive writes the server's self-backup to w: a tar archive of a
// manifest, a consistent dump of the database and the data directory,
// encrypted with age to src.Recipient before a byte leaves the server, so the
// agent and the repository only ever hold ciphertext. The dump is first
// written to a private working directory (tar needs each entry's size up
// front), which is removed on every path out of this function that the
// process survives; one left by a crash is removed at the next start
// (SweepTemp).
func WriteArchive(ctx context.Context, w io.Writer, src Source) error {
	if src.Recipient == nil {
		return ErrNoKey
	}
	base, err := ensureTempBase(src)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(base, tempPrefix)
	if err != nil {
		return fmt.Errorf("selfbackup: create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	driver := src.Driver
	if driver == "" {
		driver = DriverSQLite
	}

	// Walk the data directory first: the manifest lists every entry, and
	// required files must be checked before anything is sent.
	var data []dataEntry
	if src.DataDir != "" {
		if data, err = listDataDir(ctx, src.DataDir, skipList(driver, src.DSN, src.DataDir)); err != nil {
			return err
		}
		if err := checkRequired(data, src.Required); err != nil {
			return err
		}
	}

	var dumpPath, dumpName string
	switch driver {
	case DriverSQLite:
		dumpPath, dumpName = filepath.Join(tmp, "arkeep.db"), sqliteDumpName
		if err := dumpSQLite(ctx, src.DB, dumpPath); err != nil {
			return err
		}
		if err := os.Chmod(dumpPath, 0o600); err != nil {
			return fmt.Errorf("selfbackup: protect the database copy: %w", err)
		}
	case DriverPostgres:
		dumpPath, dumpName = filepath.Join(tmp, "arkeep.pgdump"), postgresDumpName
		if err := dumpPostgres(ctx, src.DSN, dumpPath); err != nil {
			return err
		}
		if err := os.Chmod(dumpPath, 0o600); err != nil {
			return fmt.Errorf("selfbackup: protect the database copy: %w", err)
		}
	default:
		return fmt.Errorf("selfbackup: unsupported database driver %q", driver)
	}

	m := Manifest{
		Format:        manifestFormat,
		CreatedAt:     time.Now().UTC().Truncate(time.Second),
		ServerVersion: src.Version,
		Driver:        driver,
		Database:      dumpName,
		Recipient:     src.Recipient.String(),
		Entries:       []string{dumpName},
		Restore:       restoreSteps(driver),
	}
	if src.DataDir != "" {
		m.DataDir = dataDirName
		for _, e := range data {
			m.Entries = append(m.Entries, e.name)
		}
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("selfbackup: encode manifest: %w", err)
	}

	enc, err := age.Encrypt(w, src.Recipient)
	if err != nil {
		return fmt.Errorf("selfbackup: start encryption: %w", err)
	}
	tw := tar.NewWriter(enc)
	if err := writeDir(tw, archiveRoot, 0o700, m.CreatedAt); err != nil {
		return err
	}
	if err := writeBytes(tw, manifestName, append(manifest, '\n'), m.CreatedAt); err != nil {
		return err
	}
	if err := writeFile(tw, dumpName, dumpPath, 0o600); err != nil {
		return err
	}
	for _, e := range data {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.dir {
			err = writeDir(tw, e.name, e.mode, e.modTime)
		} else {
			err = writeFile(tw, e.name, e.path, e.mode)
		}
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("selfbackup: finish archive: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("selfbackup: finish encryption: %w", err)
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
		steps = append(steps, "Delete the -wal, -shm and -journal files next to the server's --db-dsn path, if any, then copy "+sqliteDumpName+" there.")
	}
	if driver == DriverPostgres {
		steps = append(steps, "When restoring as root, give the data directory (chown -R) and the directory that holds it (chown, not recursive) to the user the server runs as: arkeep:arkeep, or 100:101 for the Docker image. Keep "+dataDirName+"/grpc at mode 0700.")
	} else {
		steps = append(steps, "When restoring as root, give the data directory (chown -R), the directory that holds the SQLite file and the file itself (chown, not recursive) to the user the server runs as: arkeep:arkeep, or 100:101 for the Docker image. SQLite writes its journal next to the file, so a root-owned directory leaves the database read-only. Keep "+dataDirName+"/grpc at mode 0700.")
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
	conn, sslPassword, err := splitSSLPassword(conn)
	if err != nil {
		return err
	}
	env := os.Environ()
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	if sslPassword != "" {
		// libpq reads sslpassword from no environment variable: it goes in a
		// service file of its own, mode 0600, next to the dump.
		if strings.ContainsAny(sslPassword, "\r\n") {
			return errors.New("selfbackup: the PostgreSQL sslpassword contains a line break")
		}
		var content string
		content, conn, err = pgServiceFile(conn, sslPassword)
		if err != nil {
			return err
		}
		svc := filepath.Join(filepath.Dir(path), "pg_service.conf")
		if err := os.WriteFile(svc, []byte(content), 0o600); err != nil {
			return fmt.Errorf("selfbackup: write the pg_dump service file: %w", err)
		}
		defer func() { _ = os.Remove(svc) }()
		env = append(env, "PGSERVICEFILE="+svc)
	}
	cmd := exec.CommandContext(ctx, bin,
		"--format=custom", "--no-owner", "--no-privileges",
		"--file="+path, "--dbname="+conn)
	cmd.Env = env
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

// kvSSLPassword matches the sslpassword of a key=value PostgreSQL DSN, which
// decrypts the client's TLS key.
var kvSSLPassword = regexp.MustCompile(`(?i)(^|\s)sslpassword\s*=\s*('(?:[^'\\]|\\.)*'|\S+)\s*`)

// pgService names the section of the service file dumpPostgres writes.
const pgService = "arkeep-selfbackup"

// splitSSLPassword returns conn without its sslpassword, and the sslpassword.
func splitSSLPassword(conn string) (string, string, error) {
	if strings.HasPrefix(conn, "postgres://") || strings.HasPrefix(conn, "postgresql://") {
		u, err := url.Parse(conn)
		if err != nil {
			return "", "", fmt.Errorf("selfbackup: parse the PostgreSQL DSN: %w", err)
		}
		q := u.Query()
		v := q.Get("sslpassword")
		if v == "" {
			return conn, "", nil
		}
		q.Del("sslpassword")
		u.RawQuery = q.Encode()
		return u.String(), v, nil
	}
	m := kvSSLPassword.FindStringSubmatch(conn)
	if m == nil {
		return conn, "", nil
	}
	v := m[2]
	if len(v) >= 2 && v[0] == '\'' {
		var b strings.Builder
		for i := 1; i < len(v)-1; i++ {
			if v[i] == '\\' && i+1 < len(v)-1 {
				i++
			}
			b.WriteByte(v[i])
		}
		v = b.String()
	}
	return strings.TrimSpace(kvSSLPassword.ReplaceAllString(conn, "$1")), v, nil
}

// kvService matches the service of a key=value PostgreSQL DSN.
var kvService = regexp.MustCompile(`(?i)(^|\s)service\s*=\s*('(?:[^'\\]|\\.)*'|\S+)`)

// pgServiceFile returns the service file dumpPostgres hands pg_dump to carry
// sslPassword, and the conn that uses it. A conn that names no service gets
// a section of its own. A conn that names one keeps it: the section is copied
// from the service file libpq would read it from, with the sslpassword first
// so it wins over one the section holds, as a DSN value does. The user's own
// file is only read.
func pgServiceFile(conn, sslPassword string) (string, string, error) {
	name := dsnService(conn)
	if name == "" {
		return "[" + pgService + "]\nsslpassword=" + sslPassword + "\n", withService(conn), nil
	}
	if strings.ContainsAny(name, "[]\r\n") {
		return "", "", errors.New("selfbackup: the PostgreSQL service name is not valid")
	}
	body, err := serviceSection(name)
	if err != nil {
		return "", "", err
	}
	return "[" + name + "]\nsslpassword=" + sslPassword + "\n" + body, conn, nil
}

// dsnService returns the service a PostgreSQL DSN names, or "".
func dsnService(conn string) string {
	if strings.HasPrefix(conn, "postgres://") || strings.HasPrefix(conn, "postgresql://") {
		if u, err := url.Parse(conn); err == nil {
			return u.Query().Get("service")
		}
		return ""
	}
	m := kvService.FindStringSubmatch(conn)
	if m == nil {
		return ""
	}
	v := m[2]
	if len(v) >= 2 && v[0] == '\'' {
		var b strings.Builder
		for i := 1; i < len(v)-1; i++ {
			if v[i] == '\\' && i+1 < len(v)-1 {
				i++
			}
			b.WriteByte(v[i])
		}
		v = b.String()
	}
	return v
}

// serviceSection returns the lines of service name, looked up as libpq does:
// the file PGSERVICEFILE names, or ~/.pg_service.conf, then the
// pg_service.conf of PGSYSCONFDIR when it is set.
func serviceSection(name string) (string, error) {
	var files []string
	if f := os.Getenv("PGSERVICEFILE"); f != "" {
		files = append(files, f)
	} else if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, ".pg_service.conf"))
	}
	if d := os.Getenv("PGSYSCONFDIR"); d != "" {
		files = append(files, filepath.Join(d, "pg_service.conf"))
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("selfbackup: read the PostgreSQL service file: %w", err)
		}
		var body strings.Builder
		in, found := false, false
		for _, l := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "[") {
				in = t == "["+name+"]"
				found = found || in
				continue
			}
			if in && t != "" && !strings.HasPrefix(t, "#") {
				body.WriteString(t + "\n")
			}
		}
		if found {
			return body.String(), nil
		}
	}
	return "", fmt.Errorf("selfbackup: the PostgreSQL DSN names service %q, which no service file the server reads holds: "+
		"put sslpassword in that service's section instead of the DSN", name)
}

// withService adds service=pgService to conn.
func withService(conn string) string {
	if u, err := url.Parse(conn); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		q := u.Query()
		q.Set("service", pgService)
		u.RawQuery = q.Encode()
		return u.String()
	}
	return strings.TrimSpace(conn) + " service=" + pgService
}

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
func skipList(driver, dsn, dataDir string) func(path string) bool {
	tempDir := ""
	if dataDir != "" {
		if r, err := filepath.EvalSymlinks(dataDir); err == nil {
			tempDir = filepath.Join(r, TempDirName)
		}
	}
	isTemp := func(p string) bool { return tempDir != "" && p == tempDir }
	if driver == DriverPostgres || dsn == "" {
		return isTemp
	}
	file := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(file, '?'); i >= 0 {
		file = file[:i]
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return isTemp
	}
	// The data directory is walked through its resolved path, so compare
	// against the resolved path of the database too.
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	} else if r, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(r, filepath.Base(abs))
	}
	return func(path string) bool {
		if isTemp(path) {
			return true
		}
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

// dataEntry is one directory or regular file of the data directory.
type dataEntry struct {
	name    string // name in the archive
	path    string // path on disk
	dir     bool
	mode    fs.FileMode
	modTime time.Time
}

// listDataDir lists the directories and regular files of dir, under
// dataDirName. dir itself may be a symbolic link (a common way to put the data
// on another disk): it is resolved first, because filepath.WalkDir does not
// follow a link at its root and would silently list nothing. Links, sockets
// and other special files inside it are left out.
func listDataDir(ctx context.Context, dir string, skip func(string) bool) ([]dataEntry, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("selfbackup: resolve the data directory: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("selfbackup: read the data directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("selfbackup: the data directory %s is not a directory", dir)
	}
	var out []dataEntry
	err = filepath.WalkDir(resolved, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("selfbackup: read the data directory: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if skip(path) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("selfbackup: read the data directory: %w", err)
		}
		rel, err := filepath.Rel(resolved, path)
		if err != nil {
			return err
		}
		name := dataDirName
		if rel != "." {
			name += "/" + filepath.ToSlash(rel)
		}
		out = append(out, dataEntry{name: name, path: path, dir: d.IsDir(), mode: info.Mode().Perm(), modTime: info.ModTime().UTC()})
		return nil
	})
	return out, err
}

// checkRequired fails when a required file is not among the entries.
func checkRequired(entries []dataEntry, required []string) error {
	have := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.dir {
			have[e.name] = true
		}
	}
	for _, r := range required {
		if !have[dataDirName+"/"+filepath.ToSlash(r)] {
			return fmt.Errorf("selfbackup: the data directory has no %s: refusing to make an archive that cannot restore the server", r)
		}
	}
	return nil
}

// writeDir adds a directory entry, so extraction recreates it with its mode
// (the gRPC directory is 0700) instead of the extracting user's default.
func writeDir(tw *tar.Writer, name string, mode fs.FileMode, modTime time.Time) error {
	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeDir,
		Name:     name + "/",
		Mode:     int64(mode.Perm()),
		ModTime:  modTime,
	}); err != nil {
		return fmt.Errorf("selfbackup: write %s: %w", name, err)
	}
	return nil
}

// writeFile adds the file at path to the archive as name, with mode. Owner
// and group are 0 with no names: the restore steps chown to the user the
// server runs as.
func writeFile(tw *tar.Writer, name, path string, mode fs.FileMode) error {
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
		Mode:     int64(mode.Perm()),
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

// tempBase is where the working directories of WriteArchive are made.
func tempBase(src Source) string {
	switch {
	case src.TempDir != "":
		return src.TempDir
	case src.DataDir != "":
		return filepath.Join(src.DataDir, TempDirName)
	default:
		return os.TempDir()
	}
}

// ensureTempBase creates the working directory base at mode 0700 when it is
// the one inside the data directory, and tightens its mode if it exists.
func ensureTempBase(src Source) (string, error) {
	base := tempBase(src)
	if src.TempDir != "" || src.DataDir == "" {
		return base, nil
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", fmt.Errorf("selfbackup: create the working directory: %w", err)
	}
	if err := os.Chmod(base, 0o700); err != nil {
		return "", fmt.Errorf("selfbackup: protect the working directory: %w", err)
	}
	return base, nil
}

// SweepTemp removes working directories a crashed or killed server left
// behind (each may hold a plaintext copy of the database). Call it once at
// startup, before any archive can be written. It returns how many it removed.
func SweepTemp(src Source) (int, error) {
	base := tempBase(src)
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("selfbackup: read the working directory: %w", err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(base, e.Name())); err != nil {
			return n, fmt.Errorf("selfbackup: remove a leftover working directory: %w", err)
		}
		n++
	}
	return n, nil
}
