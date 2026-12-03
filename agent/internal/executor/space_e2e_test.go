package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/shared/proto"
)

// TestBackupE2E_SpaceFigures runs real backups and checks the figures the
// server builds its space and deduplication view from: the restic summary of
// each snapshot and the repository size reported after it.
//
//   - total_bytes_processed is the logical size of the source every time,
//     changed or not, so summing it over snapshots gives what restoring all
//     of them would write;
//   - data_added is what deduplication let through: next to nothing for an
//     unchanged source or a copy of a file already stored;
//   - data_added_packed is below data_added for compressible data;
//   - the repository size reported is the restic raw-data size, and the
//     data_added_packed of the snapshots adds up to it when nothing was pruned.
func TestBackupE2E_SpaceFigures(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t, false)
	src := env.hostPath(e2eSource)

	random := make([]byte, 3<<20) // does not compress
	rng := rand.New(rand.NewPCG(7, 9))
	for i := range random {
		random[i] = byte(rng.Uint32())
	}
	text := bytes.Repeat([]byte("2026-12-03 02:00:00 INFO backup of web-01 finished in 12s\n"), 36000) // about 2 MiB, compresses well
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("photo.raw", random)
	write("server.log", text)
	sourceSize := int64(len(random) + len(text))

	type result struct {
		summary       *restic.SnapshotSummary
		repoSizeBytes int64
	}
	run := func(name string) result {
		t.Helper()
		srcJSON, _ := json.Marshal([]string{env.path(e2eSource)})
		raw, err := json.Marshal(backupPayload{
			Sources:      string(srcJSON),
			RepoPassword: "test-password",
			Destinations: []destinationPayload{{DestinationID: "dest-1", Type: "local", RepoURL: env.repoURL}},
		})
		if err != nil {
			t.Fatal(err)
		}
		sink := &recordingSink{}
		reporter := &fakeReporter{}
		env.e.executeBackup(context.Background(), JobAssignment{JobID: name, Type: proto.JobType_JOB_TYPE_BACKUP, Payload: raw}, sink, reporter)
		res := reporter.destResults["dest-1"]
		if res.status != "succeeded" || res.summary == nil {
			t.Fatalf("%s: status %q, summary %v (%s); logs:\n%v", name, res.status, res.summary, res.errMsg, sink.logs)
		}
		return result{summary: res.summary, repoSizeBytes: reporter.repoSizes["dest-1"]}
	}
	const metadata = 64 << 10 // tree blobs and other bookkeeping a backup always adds

	first := run("first")
	if first.summary.TotalBytesProcessed != sourceSize {
		t.Errorf("first: total_bytes_processed = %d, want the source size %d", first.summary.TotalBytesProcessed, sourceSize)
	}
	if first.summary.DataAdded < sourceSize {
		t.Errorf("first: data_added = %d, want at least the source size %d", first.summary.DataAdded, sourceSize)
	}
	if packed := first.summary.DataAddedPacked; packed >= first.summary.DataAdded || packed < int64(len(random)) {
		t.Errorf("first: data_added_packed = %d, want below data_added %d (the log compresses) and above the random part %d",
			packed, first.summary.DataAdded, len(random))
	}

	unchanged := run("unchanged")
	if unchanged.summary.TotalBytesProcessed != sourceSize {
		t.Errorf("unchanged: total_bytes_processed = %d, want %d", unchanged.summary.TotalBytesProcessed, sourceSize)
	}
	if unchanged.summary.DataAdded > metadata {
		t.Errorf("unchanged: data_added = %d, want next to nothing", unchanged.summary.DataAdded)
	}

	write("photo-copy.raw", random)
	duplicate := run("duplicate")
	if want := sourceSize + int64(len(random)); duplicate.summary.TotalBytesProcessed != want {
		t.Errorf("duplicate: total_bytes_processed = %d, want %d", duplicate.summary.TotalBytesProcessed, want)
	}
	if duplicate.summary.DataAdded > metadata {
		t.Errorf("duplicate: data_added = %d, want next to nothing for a copy of stored data", duplicate.summary.DataAdded)
	}

	stats, err := env.e.wrapper.Stats(context.Background(), env.dest())
	if err != nil {
		t.Fatal(err)
	}
	if duplicate.repoSizeBytes != restic.ClampInt64(stats.TotalSize) {
		t.Errorf("reported repository size %d, restic raw-data says %d", duplicate.repoSizeBytes, stats.TotalSize)
	}
	var packed, logical int64
	for _, r := range []result{first, unchanged, duplicate} {
		packed += r.summary.DataAddedPacked
		logical += r.summary.TotalBytesProcessed
	}
	// restic counts blob headers slightly differently in the two figures, so
	// they agree to within a few hundred bytes rather than exactly.
	if diff := duplicate.repoSizeBytes - packed; diff < -metadata || diff > metadata {
		t.Errorf("repository size %d, data_added_packed sums to %d: want them to match within %d", duplicate.repoSizeBytes, packed, metadata)
	}
	// What the space view shows as the deduplication ratio: three snapshots
	// of 5 to 8 MiB stored in little more than the 3 MiB of random data.
	if ratio := float64(logical) / float64(duplicate.repoSizeBytes); ratio < 4 {
		t.Errorf("logical %d over stored %d = %.2f, want above 4", logical, duplicate.repoSizeBytes, ratio)
	}
}
