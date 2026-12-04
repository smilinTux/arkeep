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
// snapshots with the self-backup tag and the tag of their archive key (two
// different keys), keeps the newest two across both keys, and reads the
// newest back with restic dump: what plain restic does in the recovery kit's
// commands. Snapshots of the user that carry the old tag of earlier builds, a
// tag differing only in case, a longer tag with the same prefix, or the key
// tag alone all survive the forget.
func TestBackupFromReader_RoundTripAndKeepLast(t *testing.T) {
	ctx := context.Background()
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	const tag = "arkeep:server-self-backup"

	foreign := map[string]bool{}
	for _, tags := range [][]string{
		{"policy:x"},
		{"arkeep-server"},
		{"Arkeep:Server-Self-Backup"},
		{"arkeep:server-self-backup-old"},
		{"arkeep:server-key:aaaaaaaaaaaaaaaa"},
	} {
		res, err := w.BackupFromReader(ctx, dest, restic.ReaderBackupOptions{Filename: "other.bin", Tags: tags}, strings.NewReader("unrelated"), nil)
		if err != nil {
			t.Fatalf("backup %v: %v", tags, err)
		}
		foreign[res.SnapshotID] = true
	}

	var last string
	keyTags := []string{"arkeep:server-key:aaaaaaaaaaaaaaaa", "arkeep:server-key:aaaaaaaaaaaaaaaa", "arkeep:server-key:bbbbbbbbbbbbbbbb"}
	for i, body := range []string{"archive one", "archive two", "archive three"} {
		res, err := w.BackupFromReader(ctx, dest, restic.ReaderBackupOptions{
			Filename: "arkeep-server.tar",
			Tags:     []string{tag, keyTags[i]},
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

	if err := w.ForgetKeepLast(ctx, dest, tag, 2); err != nil {
		t.Fatalf("forget: %v", err)
	}
	snaps, err := w.Snapshots(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	tagged, kept := 0, 0
	for _, s := range snaps {
		switch {
		case foreign[s.ID]:
			kept++
		case len(s.Tags) == 2:
			tagged++
		}
	}
	if tagged != 2 || kept != len(foreign) {
		t.Errorf("after forget: %d self-backups, %d other snapshots, want 2 and %d (%+v)", tagged, kept, len(foreign), snaps)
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
