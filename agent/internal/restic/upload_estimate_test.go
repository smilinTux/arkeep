package restic

import (
	"encoding/json"
	"slices"
	"testing"

	"go.uber.org/zap"
)

// verboseLine is a verbose_status event as restic 0.20 prints it for a new
// file during backup --verbose --json.
func verboseLine(action string, data, meta uint64) ProgressEvent {
	raw, _ := json.Marshal(map[string]any{
		"message_type": "verbose_status", "action": action, "item": "/srv/f",
		"data_size": data, "data_size_in_repo": data, "metadata_size": meta, "metadata_size_in_repo": meta,
	})
	return ProgressEvent{MessageType: "verbose_status", Raw: string(raw)}
}

func status(elapsed uint64) ProgressEvent {
	return ProgressEvent{MessageType: "status", PercentDone: 1, SecondsElapsed: elapsed}
}

// TestWithUploadEstimate follows a throttled backup the way restic 0.20 runs
// one: everything is read within a second, then the upload goes on at the
// limit while restic's status events only count the seconds.
func TestWithUploadEstimate(t *testing.T) {
	var got []ProgressEvent
	fn := withUploadEstimate(1024, func(ev ProgressEvent) error { // 1 MiB/s
		got = append(got, ev)
		return nil
	})

	const mib = 1024 * 1024
	for _, ev := range []ProgressEvent{
		{MessageType: "verbose_status", Raw: `{"message_type":"verbose_status","action":"scan_finished","data_size":99999999}`},
		status(0),
		verboseLine("new", 3*mib, 0),
		verboseLine("unchanged", 0, 0),
		verboseLine("modified", 1*mib, 512),
		status(1),
		status(1),
		status(3),
		status(5),
		status(9),
		{MessageType: "summary", SnapshotID: "abc"},
	} {
		if err := fn(ev); err != nil {
			t.Fatal(err)
		}
	}

	for _, ev := range got {
		if ev.MessageType == "verbose_status" {
			t.Fatalf("a verbose_status event was forwarded: %s", ev.Raw)
		}
	}
	if len(got) != 7 {
		t.Fatalf("forwarded %d events, want 6 status and the summary", len(got))
	}
	total := uint64(4*mib + 512)
	for i, want := range []UploadEstimate{
		{TotalBytes: 0, BytesDone: 0, SecondsRemaining: 0},
		{TotalBytes: total, BytesDone: mib, SecondsRemaining: 4},
		{TotalBytes: total, BytesDone: mib, SecondsRemaining: 4},
		{TotalBytes: total, BytesDone: 3 * mib, SecondsRemaining: 2},
		// Caught up: nothing left by the estimate, restic is still running.
		{TotalBytes: total, BytesDone: total, SecondsRemaining: 0},
		{TotalBytes: total, BytesDone: total, SecondsRemaining: 0},
	} {
		est := got[i].UploadEstimate
		if est == nil {
			t.Fatalf("status %d has no upload estimate", i)
		}
		want.LimitBytesPerSecond = mib
		if *est != want {
			t.Errorf("status %d: estimate = %+v, want %+v", i, *est, want)
		}
	}
	if got[6].MessageType != "summary" || got[6].UploadEstimate != nil {
		t.Errorf("summary = %+v, want it forwarded as is", got[6])
	}
}

// TestWithUploadEstimate_DataArrivesLate checks that time spent waiting for
// data does not count as upload: the queue only sends what was read.
func TestWithUploadEstimate_DataArrivesLate(t *testing.T) {
	var last *UploadEstimate
	fn := withUploadEstimate(1, func(ev ProgressEvent) error { last = ev.UploadEstimate; return nil }) // 1 KiB/s
	_ = fn(status(100))
	_ = fn(verboseLine("new", 4096, 0))
	_ = fn(status(101))
	if last.BytesDone != 1024 || last.SecondsRemaining != 3 {
		t.Errorf("estimate = %+v, want 1024 bytes done and 3 s left", *last)
	}
}

// readStatus is a status event of a backup still reading: restic has read
// read bytes by elapsed seconds.
func readStatus(elapsed, read uint64) ProgressEvent {
	return ProgressEvent{MessageType: "status", PercentDone: 0.5, SecondsElapsed: elapsed, BytesDone: read}
}

// TestWithUploadEstimate_LargeFileReadAtTheLimit follows a large new file
// the way restic 0.20 backs it up with an upload limit: its pack uploader
// holds the reading back to about the limit, and the file reports what it
// added only once it is read (seen with 320 MiB at 8 MiB/s: 45 s of reading,
// then 4 s more). The bytes read while it is unfinished count as bytes to
// upload, so the estimate does not jump to the whole file left at the end.
func TestWithUploadEstimate_LargeFileReadAtTheLimit(t *testing.T) {
	var last UploadEstimate
	fn := withUploadEstimate(1024, func(ev ProgressEvent) error { // 1 MiB/s
		if ev.UploadEstimate != nil {
			last = *ev.UploadEstimate
		}
		return nil
	})
	const mib = 1024 * 1024
	for s := uint64(1); s <= 30; s++ {
		_ = fn(readStatus(s, (s+2)*mib)) // reading runs 2 MiB ahead of the upload
		if last.TotalBytes != (s+2)*mib || last.BytesDone != s*mib || last.SecondsRemaining != 2 {
			t.Fatalf("at %d s: estimate = %+v, want %d MiB read, %d MiB sent, 2 s left", s, last, s+2, s)
		}
	}
	_ = fn(verboseLine("new", 32*mib, 0))
	_ = fn(status(31))
	if last.TotalBytes != 32*mib || last.BytesDone != 31*mib || last.SecondsRemaining != 1 {
		t.Errorf("once the file is read: estimate = %+v, want 31 of 32 MiB sent and 1 s left", last)
	}
}

// TestWithUploadEstimate_Stdin follows a command backup: restic reads one
// file from the command's output for the whole run, with no total, and
// reports what it added at the very end.
func TestWithUploadEstimate_Stdin(t *testing.T) {
	var last UploadEstimate
	fn := withUploadEstimate(1024, func(ev ProgressEvent) error {
		if ev.UploadEstimate != nil {
			last = *ev.UploadEstimate
		}
		return nil
	})
	const mib = 1024 * 1024
	_ = fn(ProgressEvent{MessageType: "verbose_status", Raw: `{"message_type":"verbose_status","action":"scan_finished","data_size":0}`})
	_ = fn(ProgressEvent{MessageType: "status", SecondsElapsed: 4, BytesDone: 10 * mib})
	if last.TotalBytes != 10*mib || last.BytesDone != 4*mib || last.SecondsRemaining != 6 {
		t.Errorf("while reading: estimate = %+v, want 4 of 10 MiB sent and 6 s left", last)
	}
	// The file is read: what it added takes the place of what was read.
	_ = fn(verboseLine("new", 10*mib, 0))
	_ = fn(ProgressEvent{MessageType: "status", SecondsElapsed: 5, BytesDone: 10 * mib})
	if last.TotalBytes != 10*mib || last.BytesDone != 5*mib || last.SecondsRemaining != 5 {
		t.Errorf("once read: estimate = %+v, want 5 of 10 MiB sent and 5 s left", last)
	}
}

// TestWithUploadEstimate_Deduplicated checks that a file read in full but
// mostly deduplicated shrinks the bytes to upload to what it really added.
func TestWithUploadEstimate_Deduplicated(t *testing.T) {
	var last UploadEstimate
	fn := withUploadEstimate(1024, func(ev ProgressEvent) error {
		if ev.UploadEstimate != nil {
			last = *ev.UploadEstimate
		}
		return nil
	})
	const mib = 1024 * 1024
	_ = fn(readStatus(1, 8*mib))
	if last.TotalBytes != 8*mib {
		t.Fatalf("while reading: estimate = %+v, want 8 MiB to upload", last)
	}
	raw, _ := json.Marshal(map[string]any{
		"message_type": "verbose_status", "action": "modified", "item": "/srv/vm.img",
		"data_size": 8 * mib, "data_size_in_repo": 512 * 1024, "metadata_size": 0, "metadata_size_in_repo": 0,
	})
	_ = fn(ProgressEvent{MessageType: "verbose_status", Raw: string(raw)})
	_ = fn(readStatus(2, 8*mib))
	if last.TotalBytes != 512*1024 || last.BytesDone != 512*1024 || last.SecondsRemaining != 0 {
		t.Errorf("once read: estimate = %+v, want the 512 KiB it added, sent", last)
	}
}

// TestWithUploadEstimate_NoLimit checks that a backup without an upload
// limit is reported exactly as restic reports it.
func TestWithUploadEstimate_NoLimit(t *testing.T) {
	var got []ProgressEvent
	fn := withUploadEstimate(0, func(ev ProgressEvent) error { got = append(got, ev); return nil })
	_ = fn(status(3))
	if len(got) != 1 || got[0].UploadEstimate != nil {
		t.Errorf("got %+v, want the status event unchanged", got)
	}
}

func TestEstimateUpload_Args(t *testing.T) {
	w := NewWrapperWithBinaries("restic", "rclone", zap.NewNop())
	w.SetDefaultLimits(Limits{UploadKiB: 2048})
	args := buildBackupArgs(BackupOptions{Sources: []string{"/srv"}}, "linux")

	cases := []struct {
		name    string
		dest    Destination
		verbose bool
	}{
		{"agent default on a remote destination", Destination{Type: DestS3}, true},
		{"policy limit on a local destination", Destination{Type: DestLocal, Limits: Limits{UploadKiB: 100}}, true},
		// The agent default protects the network, not a local disk.
		{"no limit on a local destination", Destination{Type: DestLocal}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := w.estimateUpload(tc.dest, args, nil)
			if slices.Contains(got, "--verbose") != tc.verbose {
				t.Fatalf("args = %v, want --verbose %v", got, tc.verbose)
			}
			if tc.verbose {
				want := []string{"backup", "--json", "--verbose", "--", "/srv"}
				if !slices.Equal(got, want) {
					t.Errorf("args = %v, want %v", got, want)
				}
			}
		})
	}
	if slices.Contains(args, "--verbose") {
		t.Errorf("withVerbose changed its input: %v", args)
	}
}

func TestWithVerbose_Stdin(t *testing.T) {
	args := buildStdinBackupArgs(StdinBackupOptions{Command: "pg_dump"}, nil, "linux")
	got := withVerbose(args)
	if got[1] != "--json" || got[2] != "--verbose" || slices.Index(got, "--verbose") > slices.Index(got, "--") {
		t.Errorf("args = %v, want --verbose right after --json, before --", got)
	}
}
