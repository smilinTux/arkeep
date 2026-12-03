package executor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	"github.com/arkeep-io/arkeep/shared/proto"
)

// resticStatusLine is a status event as restic 0.20 prints it during a backup.
const resticStatusLine = `{"message_type":"status","seconds_elapsed":3,"seconds_remaining":41,"percent_done":0.58,` +
	`"total_files":127,"files_done":123,"total_bytes":4200000000,"bytes_done":2436000000,"error_count":1,` +
	`"current_files":["/srv/photos/video/clip-4.mov","/srv/photos/video/clip-5.mov"]}`

// TestProgressLogger checks that a backup's status event reaches the job log
// with every figure the GUI shows (rate and ETA, current files) and with the
// destination and command source it belongs to.
func TestProgressLogger(t *testing.T) {
	var ev restic.ProgressEvent
	if err := json.Unmarshal([]byte(resticStatusLine), &ev); err != nil {
		t.Fatal(err)
	}
	sink := &recordingSink{}
	if err := progressLogger(sink, "job-1", "dest-1", "pg-dump")(ev); err != nil {
		t.Fatalf("progressLogger: %v", err)
	}
	if len(sink.logs) != 1 {
		t.Fatalf("got %d log lines, want 1", len(sink.logs))
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(sink.logs[0]), &got); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	for key, want := range map[string]any{
		"message_type":      "status",
		"destination_id":    "dest-1",
		"source":            "pg-dump",
		"percent_done":      0.58,
		"seconds_elapsed":   3.0,
		"seconds_remaining": 41.0,
		"files_done":        123.0,
		"total_files":       127.0,
		"bytes_done":        2436000000.0,
		"total_bytes":       4200000000.0,
		"error_count":       1.0,
	} {
		if got[key] != want {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
	files, _ := got["current_files"].([]any)
	if len(files) != 2 || files[0] != "/srv/photos/video/clip-4.mov" {
		t.Errorf("current_files = %v", got["current_files"])
	}
}

// TestProgressLogger_RegularSourcesHaveNoSource checks that the events of the
// regular sources carry no source, and that fields restic did not send stay
// out of the line.
func TestProgressLogger_RegularSourcesHaveNoSource(t *testing.T) {
	sink := &recordingSink{}
	_ = progressLogger(sink, "job-1", "dest-1", "")(restic.ProgressEvent{MessageType: "status", PercentDone: 0.1})
	var got map[string]any
	if err := json.Unmarshal([]byte(sink.logs[0]), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source", "seconds_remaining", "current_files", "error_count"} {
		if _, ok := got[key]; ok {
			t.Errorf("%s present in %s", key, sink.logs[0])
		}
	}
	if got["destination_id"] != "dest-1" {
		t.Errorf("destination_id = %v", got["destination_id"])
	}
}

// TestBackupE2E_ProgressNamesTheDestination runs a real backup to two
// destinations and checks that each restic event in the job log names the
// destination being written, so the GUI can show which one is in progress.
func TestBackupE2E_ProgressNamesTheDestination(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t, false)
	env.writeSource(t)
	// A second, empty repository: restic initialises it on the first backup.
	second := filepath.Join(t.TempDir(), "repo-2")
	if err := os.MkdirAll(second, 0o700); err != nil {
		t.Fatal(err)
	}

	srcJSON, _ := json.Marshal([]string{env.path(e2eSource)})
	raw, err := json.Marshal(backupPayload{
		Sources:      string(srcJSON),
		RepoPassword: "test-password",
		Destinations: []destinationPayload{
			{DestinationID: "dest-1", Type: "local", RepoURL: env.repoURL},
			{DestinationID: "dest-2", Type: "local", RepoURL: second},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &recordingSink{}
	reporter := &fakeReporter{}
	env.e.executeBackup(context.Background(), JobAssignment{JobID: "backup-1", Type: proto.JobType_JOB_TYPE_BACKUP, Payload: raw}, sink, reporter)
	if got := lastStatus(reporter); got != "succeeded" {
		t.Fatalf("backup status = %q (%s); logs:\n%v", got, reporter.lastMsg, sink.logs)
	}

	var summaries []string
	for _, line := range sink.logs {
		var ev progressEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.MessageType == "" {
			continue // a plain log line
		}
		if ev.DestinationID != "dest-1" && ev.DestinationID != "dest-2" {
			t.Errorf("event without its destination: %s", line)
		}
		if ev.MessageType == "summary" {
			summaries = append(summaries, ev.DestinationID)
		}
	}
	if !slices.Equal(summaries, []string{"dest-1", "dest-2"}) {
		t.Errorf("summaries for %v, want one per destination in order", summaries)
	}
}

// TestProgressLogger_UploadEstimate checks that the upload estimate the
// wrapper adds to a throttled backup reaches the job log.
func TestProgressLogger_UploadEstimate(t *testing.T) {
	sink := &recordingSink{}
	ev := restic.ProgressEvent{MessageType: "status", PercentDone: 1, UploadEstimate: &restic.UploadEstimate{
		LimitBytesPerSecond: 1048576, TotalBytes: 30000000, BytesDone: 10485760, SecondsRemaining: 19,
	}}
	_ = progressLogger(sink, "job-1", "dest-1", "")(ev)
	var got struct {
		UploadEstimate map[string]float64 `json:"upload_estimate"`
	}
	if err := json.Unmarshal([]byte(sink.logs[0]), &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]float64{
		"limit_bytes_per_second": 1048576, "total_bytes": 30000000, "bytes_done": 10485760, "seconds_remaining": 19,
	} {
		if got.UploadEstimate[key] != want {
			t.Errorf("upload_estimate.%s = %v, want %v in %s", key, got.UploadEstimate[key], want, sink.logs[0])
		}
	}
}
