package restic_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
)

// TestBackupFromReader_RoundTripAndKeepLast stores three streams as stdin
// snapshots with one tag, keeps the newest two, and reads the newest back with
// restic dump: what plain restic does in the recovery kit's commands. A
// snapshot without the tag survives the forget.
func TestBackupFromReader_RoundTripAndKeepLast(t *testing.T) {
	ctx := context.Background()
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)

	other, err := w.BackupFromReader(ctx, dest, restic.ReaderBackupOptions{Filename: "other.bin", Tags: []string{"policy:x"}}, strings.NewReader("unrelated"), nil)
	if err != nil {
		t.Fatalf("backup other: %v", err)
	}

	var last string
	for i, body := range []string{"archive one", "archive two", "archive three"} {
		res, err := w.BackupFromReader(ctx, dest, restic.ReaderBackupOptions{
			Filename: "arkeep-server.tar",
			Tags:     []string{"arkeep-server"},
			Host:     "test-host",
		}, strings.NewReader(body), nil)
		if err != nil {
			t.Fatalf("backup %d: %v", i, err)
		}
		if res.SnapshotID == "" {
			t.Fatalf("backup %d: no snapshot id", i)
		}
		last = res.SnapshotID
	}

	if err := w.ForgetKeepLast(ctx, dest, "arkeep-server", 2); err != nil {
		t.Fatalf("forget: %v", err)
	}
	snaps, err := w.Snapshots(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	tagged, untagged := 0, 0
	for _, s := range snaps {
		switch {
		case len(s.Tags) == 1 && s.Tags[0] == "arkeep-server":
			tagged++
		case s.ID == other.SnapshotID:
			untagged++
		}
	}
	if tagged != 2 || untagged != 1 {
		t.Errorf("after forget: %d tagged, %d other snapshots, want 2 and 1 (%+v)", tagged, untagged, snaps)
	}

	var out bytes.Buffer
	if err := w.Dump(ctx, dest, last, "/arkeep-server.tar", false, &out); err != nil {
		t.Fatalf("dump: %v", err)
	}
	if out.String() != "archive three" {
		t.Errorf("dump = %q, want the newest archive", out.String())
	}
}

// failingReader returns some data, then an error that is not io.EOF.
type failingReader struct{ sent int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.sent < 3 {
		r.sent++
		return copy(p, "partial archive data"), nil
	}
	return 0, errors.New("server went away")
}

// TestBackupFromReader_StreamErrorFails checks that a stream cut short is an
// error and leaves no snapshot behind: a truncated archive must never become
// the latest self-backup.
func TestBackupFromReader_StreamErrorFails(t *testing.T) {
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	_, err := w.BackupFromReader(context.Background(), dest, restic.ReaderBackupOptions{Filename: "a.tar", Tags: []string{"arkeep-server"}}, &failingReader{}, nil)
	if err == nil || !strings.Contains(err.Error(), "server went away") {
		t.Fatalf("err = %v, want the stream error", err)
	}
	snaps, err := w.Snapshots(context.Background(), dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 0 {
		t.Errorf("a snapshot of the truncated stream was saved: %+v", snaps)
	}
}
