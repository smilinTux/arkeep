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
	"strings"
	"testing"

	"go.uber.org/zap"
	gormlogger "gorm.io/gorm/logger"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
)

// untar extracts every regular file of the archive into dir and returns the
// names it saw, in order.
func untar(t *testing.T, r io.Reader, dir string) []string {
	t.Helper()
	var names []string
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if strings.Contains(h.Name, "..") || filepath.IsAbs(h.Name) {
			t.Fatalf("unsafe archive entry %q", h.Name)
		}
		if h.Mode != 0o600 {
			t.Errorf("%s: mode %o, want 600", h.Name, h.Mode)
		}
		names = append(names, h.Name)
		p := filepath.Join(dir, filepath.FromSlash(h.Name))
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

// TestWriteArchive_SQLiteRoundTrip dumps a live SQLite database and its data
// directory, extracts the archive, and opens the copy with the server's own
// db.New: the data written before the dump is there, the copy passes SQLite's
// integrity check, and the files of the data directory came along while the
// database file inside it did not.
func TestWriteArchive_SQLiteRoundTrip(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	dsn := filepath.Join(dataDir, "arkeep.db")
	if err := os.WriteFile(dsn, mustRead(t, dbtest.Path(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	gdb, err := db.New(db.Config{Driver: "sqlite", DSN: dsn, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if s, err := gdb.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := gdb.Exec("INSERT INTO settings (key, value, updated_at) VALUES ('roundtrip.marker', 'v1', CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "ca.key"), []byte("test-ca-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "certs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "certs", "server.crt"), []byte("test-cert"), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := WriteArchive(ctx, &buf, Source{Driver: DriverSQLite, DSN: dsn, DB: gdb, DataDir: dataDir, Version: "v-test", TempDir: t.TempDir()}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}

	out := t.TempDir()
	names := untar(t, &buf, out)
	if len(names) == 0 || names[0] != manifestName {
		t.Fatalf("first entry = %v, want the manifest first", names)
	}
	for _, n := range names {
		if strings.HasPrefix(n, dataDirName+"/arkeep.db") {
			t.Errorf("the live database file %s was copied from the data directory", n)
		}
	}

	var m Manifest
	if err := json.Unmarshal(mustRead(t, filepath.Join(out, manifestName)), &m); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if m.Format != manifestFormat || m.Driver != DriverSQLite || m.Database != sqliteDumpName || m.ServerVersion != "v-test" || m.DataDir != dataDirName {
		t.Errorf("manifest = %+v", m)
	}
	if got := string(mustRead(t, filepath.Join(out, dataDirName, "ca.key"))); got != "test-ca-key" {
		t.Errorf("ca.key = %q", got)
	}
	if got := string(mustRead(t, filepath.Join(out, dataDirName, "certs", "server.crt"))); got != "test-cert" {
		t.Errorf("certs/server.crt = %q", got)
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

// TestWriteArchive_NoTemporaryFilesLeft checks the dump is removed once sent.
func TestWriteArchive_NoTemporaryFilesLeft(t *testing.T) {
	tmp := t.TempDir()
	if err := WriteArchive(context.Background(), io.Discard, Source{Driver: DriverSQLite, DB: dbtest.New(t), TempDir: tmp}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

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
	gdb, err := db.New(db.Config{Driver: "postgres", DSN: dsn, Logger: zap.NewNop(), LogLevel: gormlogger.Silent})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := gdb.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := gdb.Exec("DELETE FROM settings WHERE key = 'roundtrip.marker'").Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Exec("INSERT INTO settings (key, value, updated_at) VALUES ('roundtrip.marker', 'pg', NOW())").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteArchive(ctx, &buf, Source{Driver: DriverPostgres, DSN: dsn, DB: gdb, TempDir: t.TempDir()}); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	out := t.TempDir()
	untar(t, &buf, out)

	if _, err := sqlDB.Exec("DROP DATABASE IF EXISTS arkeep_restore_test"); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec("CREATE DATABASE arkeep_restore_test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = sqlDB.Exec("DROP DATABASE IF EXISTS arkeep_restore_test") })

	conn, password, err := splitPostgresPassword(dsn)
	if err != nil {
		t.Fatal(err)
	}
	target := withDatabase(t, conn, "arkeep_restore_test")
	cmd := exec.Command("pg_restore", "--no-owner", "--dbname="+target, filepath.Join(out, postgresDumpName))
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_restore: %v: %s", err, b)
	}

	rdb, err := sql.Open("pgx", withDatabase(t, dsn, "arkeep_restore_test"))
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
