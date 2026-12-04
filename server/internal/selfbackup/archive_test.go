package selfbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
)

// testKey is a throwaway age identity generated per test.
func testKey(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// decrypt opens an archive with id.
func decrypt(t *testing.T, archive []byte, id age.Identity) io.Reader {
	t.Helper()
	r, err := age.Decrypt(bytes.NewReader(archive), id)
	if err != nil {
		t.Fatalf("age: %v", err)
	}
	return r
}

// untar extracts the archive into dir and returns the entry names in order
// and the mode of each.
func untar(t *testing.T, r io.Reader, dir string) ([]string, map[string]os.FileMode) {
	t.Helper()
	var names []string
	modes := map[string]os.FileMode{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, modes
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if strings.Contains(h.Name, "..") || filepath.IsAbs(h.Name) {
			t.Fatalf("unsafe archive entry %q", h.Name)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: owner %d:%d %q:%q, want none", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		name := strings.TrimSuffix(h.Name, "/")
		names = append(names, name)
		modes[name] = os.FileMode(h.Mode)
		p := filepath.Join(dir, filepath.FromSlash(name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// openTestSQLite copies the migrated test database to path and opens it.
func openTestSQLite(t *testing.T, path string) *gorm.DB {
	t.Helper()
	if err := os.WriteFile(path, mustRead(t, dbtest.Path(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	gdb, err := db.New(db.Config{Driver: "sqlite", DSN: path, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if s, err := gdb.DB(); err == nil {
			_ = s.Close()
		}
	})
	return gdb
}

// writeTestDataDir lays out a data directory like auto-PKI makes one.
func writeTestDataDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "grpc"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"ca.key": 0o600, "ca.crt": 0o644, "server.key": 0o600, "server.crt": 0o644} {
		if err := os.WriteFile(filepath.Join(dir, "grpc", name), []byte("test-"+name), mode); err != nil {
			t.Fatal(err)
		}
		// WriteFile honours the umask; set the mode exactly.
		if err := os.Chmod(filepath.Join(dir, "grpc", name), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "grpc"), 0o700); err != nil {
		t.Fatal(err)
	}
}

var testRequired = []string{"grpc/ca.crt", "grpc/ca.key", "grpc/server.crt", "grpc/server.key"}

// TestWriteArchive_SQLiteRoundTrip dumps a live SQLite database and its data
// directory, reached through a symbolic link, decrypts and extracts the
// archive, and opens the copy with the server's own db.New: the data written
// before the dump is there, the copy passes SQLite's integrity check, the
// files and directories of the data directory came along with their modes,
// the manifest lists them, and the database file inside it did not.
func TestWriteArchive_SQLiteRoundTrip(t *testing.T) {
	ctx := context.Background()
	real := t.TempDir()
	dsn := filepath.Join(real, "arkeep.db")
	gdb := openTestSQLite(t, dsn)
	if err := gdb.Exec("INSERT INTO settings (key, value, updated_at) VALUES ('roundtrip.marker', 'v1', CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	writeTestDataDir(t, real)
	// The data directory is a link to another disk, a common layout.
	dataDir := filepath.Join(t.TempDir(), "data-link")
	if err := os.Symlink(real, dataDir); err != nil {
		t.Fatal(err)
	}

	id := testKey(t)
	var buf bytes.Buffer
	if err := WriteArchive(ctx, &buf, Source{
		Driver: DriverSQLite, DSN: filepath.Join(dataDir, "arkeep.db"), DB: gdb, DataDir: dataDir,
		Version: "v-test", TempDir: t.TempDir(), Required: testRequired, Recipient: id.Recipient(),
	}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}

	out := t.TempDir()
	names, modes := untar(t, decrypt(t, buf.Bytes(), id), out)
	if len(names) < 2 || names[0] != archiveRoot || names[1] != manifestName {
		t.Fatalf("first entries = %v, want the root directory then the manifest", names)
	}
	for _, n := range names {
		if strings.HasPrefix(n, dataDirName+"/arkeep.db") {
			t.Errorf("the live database file %s was copied from the data directory", n)
		}
	}
	for name, want := range map[string]os.FileMode{
		archiveRoot: 0o700, dataDirName + "/grpc": 0o700,
		dataDirName + "/grpc/ca.key": 0o600, dataDirName + "/grpc/ca.crt": 0o644,
		sqliteDumpName: 0o600,
	} {
		if got, ok := modes[name]; !ok || got != want {
			t.Errorf("%s: mode %o (present %v), want %o", name, got, ok, want)
		}
	}

	var m Manifest
	if err := json.Unmarshal(mustRead(t, filepath.Join(out, manifestName)), &m); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if m.Format != manifestFormat || m.Driver != DriverSQLite || m.Database != sqliteDumpName || m.ServerVersion != "v-test" || m.DataDir != dataDirName || m.Recipient != id.Recipient().String() {
		t.Errorf("manifest = %+v", m)
	}
	for _, want := range []string{sqliteDumpName, dataDirName, dataDirName + "/grpc", dataDirName + "/grpc/ca.key", dataDirName + "/grpc/server.crt"} {
		if !slices.Contains(m.Entries, want) {
			t.Errorf("manifest entries %v lack %s", m.Entries, want)
		}
	}
	if got := string(mustRead(t, filepath.Join(out, dataDirName, "grpc", "ca.key"))); got != "test-ca.key" {
		t.Errorf("ca.key = %q", got)
	}

	restored, err := db.New(db.Config{Driver: "sqlite", DSN: filepath.Join(out, sqliteDumpName), Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("open the restored database: %v", err)
	}
	sqlDB, _ := restored.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	var check string
	if err := sqlDB.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}
	var v string
	if err := sqlDB.QueryRow("SELECT value FROM settings WHERE key = 'roundtrip.marker'").Scan(&v); err != nil || v != "v1" {
		t.Fatalf("marker = %q, %v", v, err)
	}
}

// TestWriteArchive_UnreadableWithoutTheKey is the point of the encryption: a
// reader holding the repository and its password gets these bytes from
// restic, and they are neither a tar archive nor openable with another key.
func TestWriteArchive_UnreadableWithoutTheKey(t *testing.T) {
	dir := t.TempDir()
	writeTestDataDir(t, dir)
	id := testKey(t)
	var buf bytes.Buffer
	if err := WriteArchive(context.Background(), &buf, Source{
		Driver: DriverSQLite, DB: dbtest.New(t), DataDir: dir, TempDir: t.TempDir(), Recipient: id.Recipient(),
	}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	for _, secret := range []string{"test-ca.key", "test-server.key", "MANIFEST", "SQLite format"} {
		if bytes.Contains(buf.Bytes(), []byte(secret)) {
			t.Errorf("%q is readable in the archive", secret)
		}
	}
	if _, err := tar.NewReader(bytes.NewReader(buf.Bytes())).Next(); err == nil {
		t.Error("the archive reads as a tar stream without decryption")
	}
	if _, err := age.Decrypt(bytes.NewReader(buf.Bytes()), testKey(t)); err == nil {
		t.Error("another key decrypts the archive")
	}
	// The key the kit carries does.
	names, _ := untar(t, decrypt(t, buf.Bytes(), id), t.TempDir())
	if !slices.Contains(names, dataDirName+"/grpc/ca.key") {
		t.Errorf("decrypted entries = %v", names)
	}
}

// TestWriteArchive_Refusals: no key, or a data directory without the files
// the server needs to come back (the CA under auto-PKI), stops the archive
// before a single byte is sent.
func TestWriteArchive_Refusals(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	if err := WriteArchive(ctx, &buf, Source{Driver: DriverSQLite, DB: dbtest.New(t), TempDir: t.TempDir()}); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a key: %v, want ErrNoKey", err)
	}

	dir := t.TempDir()
	writeTestDataDir(t, dir)
	if err := os.Remove(filepath.Join(dir, "grpc", "ca.key")); err != nil {
		t.Fatal(err)
	}
	err := WriteArchive(ctx, &buf, Source{Driver: DriverSQLite, DB: dbtest.New(t), DataDir: dir, TempDir: t.TempDir(), Required: testRequired, Recipient: testKey(t).Recipient()})
	if err == nil || !strings.Contains(err.Error(), "grpc/ca.key") {
		t.Errorf("without the CA key: %v", err)
	}
	// A data directory that is a dangling link, or missing, holds nothing
	// required either.
	err = WriteArchive(ctx, &buf, Source{Driver: DriverSQLite, DB: dbtest.New(t), DataDir: filepath.Join(dir, "nope"), TempDir: t.TempDir(), Required: testRequired, Recipient: testKey(t).Recipient()})
	if err == nil {
		t.Error("a missing data directory with required files passed")
	}
	if buf.Len() != 0 {
		t.Errorf("%d bytes were written by refused archives", buf.Len())
	}
}

// TestWriteArchive_NoTemporaryFilesLeft checks the dump is removed once sent,
// and when the archive fails or is cancelled halfway.
func TestWriteArchive_NoTemporaryFilesLeft(t *testing.T) {
	tmp := t.TempDir()
	key := testKey(t).Recipient()
	if err := WriteArchive(context.Background(), io.Discard, Source{Driver: DriverSQLite, DB: dbtest.New(t), TempDir: tmp, Recipient: key}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	if err := WriteArchive(context.Background(), failingWriter{}, Source{Driver: DriverSQLite, DB: dbtest.New(t), TempDir: tmp, Recipient: key}); err == nil {
		t.Error("a broken stream did not fail the archive")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	writeTestDataDir(t, dir)
	if err := WriteArchive(ctx, io.Discard, Source{Driver: DriverSQLite, DB: dbtest.New(t), DataDir: dir, TempDir: tmp, Recipient: key}); err == nil {
		t.Error("a cancelled archive did not fail")
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stream broken") }

// TestWriteArchive_PostgresRoundTrip dumps a PostgreSQL database with pg_dump
// and restores the archive into a second database with pg_restore. It runs
// only with ARKEEP_TEST_POSTGRES_DSN (a superuser DSN of a disposable
// server) and pg_dump and pg_restore on PATH.
func TestWriteArchive_PostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("ARKEEP_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ARKEEP_TEST_POSTGRES_DSN is not set")
	}
	for _, bin := range []string{"pg_dump", "pg_restore"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed", bin)
		}
	}
	ctx := context.Background()
	// A database of its own: pg_dump dumps a whole database, and other
	// packages' tests change schemas in the given one while they run.
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	suffix := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	source, restored := "arkeep_dump_test_"+suffix, "arkeep_restore_test_"+suffix
	for _, name := range []string{source, restored} {
		if _, err := sqlDB.Exec("CREATE DATABASE " + name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = sqlDB.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	}
	sourceDSN := withDatabase(t, dsn, source)
	gdb, err := db.New(db.Config{Driver: "postgres", DSN: sourceDSN, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	gsql, _ := gdb.DB()
	t.Cleanup(func() { _ = gsql.Close() })
	if err := gdb.Exec("INSERT INTO settings (key, value, updated_at) VALUES ('roundtrip.marker', 'pg', NOW())").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}

	var buf bytes.Buffer
	id := testKey(t)
	if err := WriteArchive(ctx, &buf, Source{Driver: DriverPostgres, DSN: sourceDSN, DB: gdb, TempDir: t.TempDir(), Recipient: id.Recipient()}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	out := t.TempDir()
	untar(t, decrypt(t, buf.Bytes(), id), out)

	conn, password, err := splitPostgresPassword(dsn)
	if err != nil {
		t.Fatal(err)
	}
	target := withDatabase(t, conn, restored)
	cmd := exec.Command("pg_restore", "--no-owner", "--dbname="+target, filepath.Join(out, postgresDumpName))
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_restore: %v: %s", err, b)
	}

	rdb, err := sql.Open("pgx", withDatabase(t, dsn, restored))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rdb.Close() }()
	var v string
	if err := rdb.QueryRow("SELECT value FROM settings WHERE key = 'roundtrip.marker'").Scan(&v); err != nil || v != "pg" {
		t.Fatalf("marker = %q, %v", v, err)
	}
}

// withDatabase returns the URL DSN dsn pointing at database name.
func withDatabase(t *testing.T, dsn, name string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("ARKEEP_TEST_POSTGRES_DSN must be a URL: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

func TestSplitPostgresPassword(t *testing.T) {
	tests := []struct {
		name, dsn, wantConn, wantPassword string
	}{
		{"url", "postgres://arkeep:s3cret@db:5432/arkeep?sslmode=disable", "postgres://arkeep@db:5432/arkeep?sslmode=disable", "s3cret"},
		{"url without password", "postgres://arkeep@db/arkeep", "postgres://arkeep@db/arkeep", ""},
		{"url password in query", "postgresql://arkeep@db/arkeep?password=s3cret&sslmode=require", "postgresql://arkeep@db/arkeep?sslmode=require", "s3cret"},
		{"key value", "host=db user=arkeep password=s3cret dbname=arkeep", "host=db user=arkeep dbname=arkeep", "s3cret"},
		{"key value quoted", "host=db password='s3 cret' dbname=arkeep", "host=db dbname=arkeep", "s3 cret"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, password, err := splitPostgresPassword(tt.dsn)
			if err != nil {
				t.Fatal(err)
			}
			if conn != tt.wantConn || password != tt.wantPassword {
				t.Errorf("got (%q, %q), want (%q, %q)", conn, password, tt.wantConn, tt.wantPassword)
			}
			if tt.wantPassword != "" && strings.Contains(conn, tt.wantPassword) {
				t.Errorf("the password is still in %q", conn)
			}
		})
	}
}

func TestSplitSSLPassword(t *testing.T) {
	tests := []struct {
		name, conn, wantConn, wantSSL string
	}{
		{"url", "postgres://arkeep@db/arkeep?sslmode=verify-full&sslpassword=k3y", "postgres://arkeep@db/arkeep?sslmode=verify-full", "k3y"},
		{"url without", "postgres://arkeep@db/arkeep?sslmode=disable", "postgres://arkeep@db/arkeep?sslmode=disable", ""},
		{"key value", "host=db sslpassword=k3y sslmode=verify-full", "host=db sslmode=verify-full", "k3y"},
		{"key value quoted", `host=db sslpassword='k3 y\'s' dbname=arkeep`, "host=db dbname=arkeep", "k3 y's"},
		{"key value without", "host=db dbname=arkeep", "host=db dbname=arkeep", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, ssl, err := splitSSLPassword(tt.conn)
			if err != nil {
				t.Fatal(err)
			}
			if conn != tt.wantConn || ssl != tt.wantSSL {
				t.Errorf("got (%q, %q), want (%q, %q)", conn, ssl, tt.wantConn, tt.wantSSL)
			}
		})
	}
	if got := withService("host=db"); got != "host=db service="+pgService {
		t.Errorf("withService(kv) = %q", got)
	}
	if got := withService("postgres://db/arkeep"); got != "postgres://db/arkeep?service="+pgService {
		t.Errorf("withService(url) = %q", got)
	}
}

// TestDumpPostgres_SSLPasswordNotOnArgv runs dumpPostgres against a fake
// pg_dump that records its arguments and the service file it was given.
func TestDumpPostgres_SSLPasswordNotOnArgv(t *testing.T) {
	bin := t.TempDir()
	rec := filepath.Join(t.TempDir(), "rec")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + rec + "\ncat \"$PGSERVICEFILE\" >> " + rec + "\nstat -c %a \"$PGSERVICEFILE\" >> " + rec + "\nfor a; do case $a in --file=*) : > \"${a#--file=}\";; esac; done\n"
	if err := os.WriteFile(filepath.Join(bin, "pg_dump"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := filepath.Join(t.TempDir(), "d.pgdump")
	if err := dumpPostgres(context.Background(), "host=db user=arkeep password=pw-not-real sslpassword=ssl-not-real dbname=arkeep", out); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(got), "\n")
	var argv string
	for _, l := range lines {
		if strings.HasPrefix(l, "--") {
			argv += l + " "
		}
	}
	if strings.Contains(argv, "not-real") || !strings.Contains(argv, "service="+pgService) {
		t.Errorf("pg_dump argv = %q", argv)
	}
	if !strings.Contains(string(got), "sslpassword=ssl-not-real") || !strings.Contains(string(got), "\n600\n") {
		t.Errorf("service file = %q", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(out), "pg_service.conf")); !os.IsNotExist(err) {
		t.Errorf("the service file was left behind: %v", err)
	}
}

// TestPgServiceFile_KeepsTheUsersService checks that a DSN naming a service
// of its own keeps it: the section is copied, with the sslpassword first, from
// the file libpq would read, which is left as it was.
func TestPgServiceFile_KeepsTheUsersService(t *testing.T) {
	user := filepath.Join(t.TempDir(), "user.conf")
	const userFile = "# mine\n[other]\nhost=elsewhere\n\n[mine]\nhost=db\n  sslkey=/k.pem\nsslpassword=from-file-not-real\n"
	if err := os.WriteFile(user, []byte(userFile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", user)
	t.Setenv("PGSYSCONFDIR", "")
	const want = "[mine]\nsslpassword=ssl-not-real\nhost=db\nsslkey=/k.pem\nsslpassword=from-file-not-real\n"
	for _, conn := range []string{"service=mine dbname=arkeep", "dbname=arkeep service='mine'", "postgres://u@/arkeep?service=mine"} {
		content, got, err := pgServiceFile(conn, "ssl-not-real")
		if err != nil {
			t.Fatalf("%s: %v", conn, err)
		}
		if got != conn || content != want {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", conn, content, got, want, conn)
		}
	}
	if b, _ := os.ReadFile(user); string(b) != userFile {
		t.Errorf("the user's service file changed: %q", b)
	}

	// Found in PGSYSCONFDIR when the user's file lacks it.
	sys := t.TempDir()
	if err := os.WriteFile(filepath.Join(sys, "pg_service.conf"), []byte("[sys]\nhost=sysdb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSYSCONFDIR", sys)
	if content, _, err := pgServiceFile("service=sys", "ssl-not-real"); err != nil || content != "[sys]\nsslpassword=ssl-not-real\nhost=sysdb\n" {
		t.Errorf("system service: (%q, %v)", content, err)
	}

	// Held by no file: refused, with what to do.
	if _, _, err := pgServiceFile("service=absent", "ssl-not-real"); err == nil || !strings.Contains(err.Error(), "put sslpassword in that service's section") {
		t.Errorf("unknown service: %v", err)
	}

	// No service: one of its own, as before.
	content, conn, err := pgServiceFile("host=db", "ssl-not-real")
	if err != nil || conn != "host=db service="+pgService || content != "["+pgService+"]\nsslpassword=ssl-not-real\n" {
		t.Errorf("no service: (%q, %q, %v)", content, conn, err)
	}
}

func TestSupported(t *testing.T) {
	if err := Supported(DriverSQLite); err != nil {
		t.Errorf("sqlite: %v", err)
	}
	if err := Supported("mysql"); err == nil {
		t.Error("mysql: no error")
	}
	t.Setenv("PATH", t.TempDir())
	if err := Supported(DriverPostgres); !errors.Is(err, ErrPgDumpMissing) {
		t.Errorf("postgres without pg_dump: %v, want ErrPgDumpMissing", err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestWriteArchive_WorkingDirectoryInDataDir: without TempDir the database
// copy is made under <data-dir>/.selfbackup-tmp at mode 0700, which is never
// part of the archive and is empty afterwards; a working directory a crash
// left behind there is swept, other entries are not.
func TestWriteArchive_WorkingDirectoryInDataDir(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	writeTestDataDir(t, dataDir)
	base := filepath.Join(dataDir, TempDirName)
	// A run killed mid-way, from an earlier start, and an unrelated file.
	leftover := filepath.Join(base, tempPrefix+"123")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leftover, "arkeep.db"), []byte("plaintext copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}

	src := Source{Driver: DriverSQLite, DB: dbtest.New(t), DataDir: dataDir}
	n, err := SweepTemp(src)
	if err != nil || n != 1 {
		t.Fatalf("SweepTemp = %d, %v; want 1 removed", n, err)
	}
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the leftover working directory survived the sweep: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "keep.txt")); err != nil {
		t.Errorf("the sweep removed an unrelated file: %v", err)
	}

	id := testKey(t)
	src.Recipient = id.Recipient()
	var buf bytes.Buffer
	if err := WriteArchive(ctx, &buf, src); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	info, err := os.Stat(base)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("working directory mode = %v, %v; want 0700", info.Mode().Perm(), err)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			t.Errorf("working directory left behind: %s", e.Name())
		}
	}
	names, _ := untar(t, decrypt(t, buf.Bytes(), id), t.TempDir())
	for _, n := range names {
		if strings.Contains(n, TempDirName) {
			t.Errorf("the archive holds the working directory: %s", n)
		}
	}

	// Without a data directory nothing is swept from the shared /tmp.
	if n, err := SweepTemp(Source{TempDir: t.TempDir()}); err != nil || n != 0 {
		t.Errorf("SweepTemp of an empty directory = %d, %v", n, err)
	}
}
