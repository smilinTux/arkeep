package restic_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
)

// TestBackup_UploadEstimate runs a real backup with an upload limit: restic
// reads the incompressible 6 MiB at once and uploads them at 1 MiB/s, so
// its status events say 100% for seconds. The estimate must cover what was
// added to the repository, start below it and never pass it.
func TestBackup_UploadEstimate(t *testing.T) {
	if testing.Short() {
		t.Skip("uploads for several seconds")
	}
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	dest.Limits = restic.Limits{UploadKiB: 1024}

	src := t.TempDir()
	data := make([]byte, 6<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "random.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	var estimates []restic.UploadEstimate
	result, err := w.Backup(context.Background(), dest, restic.BackupOptions{Sources: []string{src}}, func(ev restic.ProgressEvent) error {
		if ev.MessageType == "verbose_status" {
			t.Errorf("verbose_status forwarded: %s", ev.Raw)
		}
		if ev.MessageType == "status" {
			if ev.UploadEstimate == nil {
				t.Errorf("status without an upload estimate: %s", ev.Raw)
			} else {
				estimates = append(estimates, *ev.UploadEstimate)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("backup: %v", err)
	}

	added := uint64(result.Summary.DataAdded)
	var behind bool
	var last restic.UploadEstimate
	for _, e := range estimates {
		if e.LimitBytesPerSecond != 1<<20 {
			t.Fatalf("limit = %d, want 1 MiB/s", e.LimitBytesPerSecond)
		}
		if e.BytesDone > e.TotalBytes {
			t.Fatalf("estimate past its total: %+v", e)
		}
		if e.BytesDone < last.BytesDone {
			t.Fatalf("estimate went back from %+v to %+v", last, e)
		}
		if e.TotalBytes > 0 && e.BytesDone < e.TotalBytes && e.SecondsRemaining > 0 {
			behind = true
		}
		last = e
	}
	if !behind {
		t.Errorf("no estimate with an upload still to go: %+v", estimates)
	}
	// What the files added, as the verbose events counted it, is what the
	// summary reports, up to the snapshot's own tree metadata.
	if last.TotalBytes == 0 || last.TotalBytes > added+added/10 || last.TotalBytes < added-added/10 {
		t.Errorf("estimated total %d, summary data_added %d", last.TotalBytes, added)
	}
}

// TestBackupFromCommand_UploadEstimate runs a real command backup with an
// upload limit. restic reads the command's output as one file with no total
// and reports what it added only at the end; the estimate must still count
// what was read as bytes to upload while it runs.
func TestBackupFromCommand_UploadEstimate(t *testing.T) {
	if testing.Short() {
		t.Skip("uploads for several seconds")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the command uses head and /dev/urandom")
	}
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	dest.Limits = restic.Limits{UploadKiB: 1024}

	var estimates []restic.UploadEstimate
	var firstRead *restic.UploadEstimate // at the first status with bytes read
	result, err := w.BackupFromCommand(context.Background(), dest, restic.StdinBackupOptions{
		Command: "head -c 6291456 /dev/urandom", Filename: "dump.bin",
	}, func(ev restic.ProgressEvent) error {
		if ev.MessageType == "status" && ev.UploadEstimate != nil {
			estimates = append(estimates, *ev.UploadEstimate)
			if firstRead == nil && ev.BytesDone > 0 {
				firstRead = ev.UploadEstimate
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	// The output is still being uploaded when restic first reports bytes
	// read: they are already bytes to upload.
	if firstRead == nil || firstRead.TotalBytes == 0 {
		t.Errorf("first estimate with bytes read = %+v, want them counted to upload", firstRead)
	}
	var reading bool
	for _, e := range estimates {
		if e.BytesDone > e.TotalBytes {
			t.Fatalf("estimate past its total: %+v", e)
		}
		if e.TotalBytes > 0 && e.BytesDone < e.TotalBytes && e.SecondsRemaining > 0 {
			reading = true
		}
	}
	if !reading {
		t.Errorf("no estimate with an upload still to go: %+v", estimates)
	}
	added := uint64(result.Summary.DataAdded)
	if last := estimates[len(estimates)-1]; last.TotalBytes < added-added/10 || last.TotalBytes > added+added/10 {
		t.Errorf("estimated total %d, summary data_added %d", last.TotalBytes, added)
	}
}
