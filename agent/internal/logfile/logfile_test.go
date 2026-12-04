package logfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func write(t *testing.T, w *Writer, s string) {
	t.Helper()
	if n, err := w.Write([]byte(s)); err != nil || n != len(s) {
		t.Fatalf("Write(%q) = %d, %v", s, n, err)
	}
}

func TestOpenCreatesDirectoryAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "deep", "agent.log")
	w, err := Open(path, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	write(t, w, "one\n")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = Open(path, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	write(t, w, "two\n")
	_ = w.Close()
	if got := read(t, path); got != "one\ntwo\n" {
		t.Errorf("file = %q, want both lines (appended across opens)", got)
	}
}

func TestOpenValidatesArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	if _, err := Open(path, 0, 1); err == nil {
		t.Error("Open with max size 0 succeeded")
	}
	if _, err := Open(path, 10, -1); err == nil {
		t.Error("Open with negative backups succeeded")
	}
}

func TestRotationKeepsOrderAndBackupLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	w, err := Open(path, 20, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	// Each line is 10 bytes: two fit in the live file, the third rotates it.
	for i := 1; i <= 8; i++ {
		write(t, w, fmt.Sprintf("line %04d\n", i))
	}
	if got, want := read(t, path), "line 0007\nline 0008\n"; got != want {
		t.Errorf("live file = %q, want %q", got, want)
	}
	if got, want := read(t, path+".1"), "line 0005\nline 0006\n"; got != want {
		t.Errorf(".1 = %q, want %q", got, want)
	}
	if got, want := read(t, path+".2"), "line 0003\nline 0004\n"; got != want {
		t.Errorf(".2 = %q, want %q", got, want)
	}
	if exists(path + ".3") {
		t.Error(".3 exists: more backups kept than asked for")
	}
}

func TestZeroBackupsTruncates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	w, err := Open(path, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	for i := 1; i <= 3; i++ {
		write(t, w, fmt.Sprintf("line %04d\n", i))
	}
	if got, want := read(t, path), "line 0003\n"; got != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if exists(path + ".1") {
		t.Error("a backup exists with maxBackups 0")
	}
}

func TestOversizedWriteGoesInWholeIntoAFreshFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	w, err := Open(path, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	write(t, w, "abc\n")
	big := strings.Repeat("x", 50) + "\n"
	write(t, w, big)
	if got := read(t, path); got != big {
		t.Errorf("live file = %q, want the whole big write", got)
	}
	if got := read(t, path+".1"); got != "abc\n" {
		t.Errorf(".1 = %q", got)
	}
	// A big write into an empty file must not rotate an empty file away.
	write(t, w, "next\n")
	if got := read(t, path+".1"); got != big {
		t.Errorf(".1 = %q, want the big write", got)
	}
}

func TestReopenCountsExistingSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	if err := os.WriteFile(path, []byte("123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := Open(path, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	write(t, w, "abcdefgh\n")
	if got := read(t, path+".1"); got != "123456789\n" {
		t.Errorf(".1 = %q, want the file from before the restart", got)
	}
}

// A rotation that cannot move the files must not lose or reorder lines: the
// log keeps growing and the next attempt comes later.
func TestFailedRotationKeepsWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	blocker := path + ".1"
	if err := os.MkdirAll(blocker, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocker, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := Open(path, 20, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	var want strings.Builder
	for i := 1; i <= 6; i++ {
		line := fmt.Sprintf("line %04d\n", i)
		want.WriteString(line)
		write(t, w, line)
	}
	if got := read(t, path); got != want.String() {
		t.Errorf("file = %q, want all lines in order", got)
	}

	// Once the way is clear the next write after the retry threshold rotates.
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	for i := 7; i <= 9; i++ {
		write(t, w, fmt.Sprintf("line %04d\n", i))
	}
	if !exists(blocker) || read(t, blocker) == "" {
		t.Error("rotation did not resume after the blockage ended")
	}
	if read(t, path) == want.String() {
		t.Error("live file was not replaced")
	}
}

func TestConcurrentWritesAreWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	w, err := Open(path, 1000, 100)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				_, _ = fmt.Fprintf(w, "goroutine %d line %03d padding\n", g, i)
			}
		}()
	}
	wg.Wait()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines := 0
	entries, _ := filepath.Glob(path + "*")
	for _, p := range entries {
		var b bytes.Buffer
		b.WriteString(read(t, p))
		for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
			if !strings.HasPrefix(l, "goroutine ") || !strings.HasSuffix(l, " padding") {
				t.Fatalf("torn line %q in %s", l, p)
			}
			lines++
		}
	}
	if lines != 800 {
		t.Errorf("found %d lines, want 800 (backups kept are enough for all)", lines)
	}
}

func TestWriteAfterClose(t *testing.T) {
	w, err := Open(filepath.Join(t.TempDir(), "agent.log"), 100, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Write after Close error = %v, want os.ErrClosed", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close error = %v", err)
	}
	if err := w.Sync(); err != nil {
		t.Errorf("Sync after Close error = %v", err)
	}
}
