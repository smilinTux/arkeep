package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/agent/internal/restic"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/retention"
)

// fakeResticLogging writes a fake restic that records each call's arguments
// on one line of the returned log file and exits with code.
func fakeResticLogging(t *testing.T, code string) (script, callLog string) {
	t.Helper()
	dir := t.TempDir()
	callLog = filepath.Join(dir, "calls")
	script = filepath.Join(dir, "fake-restic.sh")
	body := "#!/bin/sh\necho \"$*\" >> '" + callLog + "'\nexit " + code + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, callLog
}

func resticCalls(t *testing.T, callLog string) []string {
	t.Helper()
	data, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func runRetentionJob(t *testing.T, script string, payload retentionSweepPayload) *fakeReporter {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	e := New(restic.NewWrapperWithBinaries(script, "/fake/rclone", zap.NewNop()), nil, nil, zap.NewNop(), "", "")
	reporter := &fakeReporter{}
	job := JobAssignment{JobID: "job-1", Type: proto.JobType_JOB_TYPE_FORGET, Payload: raw}
	e.executeRetention(context.Background(), job, fakeSink{}, reporter)
	return reporter
}

var testDest = destinationPayload{DestinationID: "dest-1", Type: "s3", RepoURL: "s3:s3.example.com/b/"}

// TestExecuteRetention_OptionsAndSeparatePrune: a sweep of a destination with
// its own prune schedule forgets without --prune and passes the keep-within
// and keep-tag rules.
func TestExecuteRetention_OptionsAndSeparatePrune(t *testing.T) {
	script, callLog := fakeResticLogging(t, "0")
	reporter := runRetentionJob(t, script, retentionSweepPayload{
		Destination:  testDest,
		RepoPassword: "pw",
		Retention: retentionPayload{Daily: 7, Options: retention.Options{
			WithinDaily: "30d", KeepTags: []string{"keep"},
		}},
		Tags:  []string{"policy:abc"},
		Prune: &retention.Prune{Separate: true, MaxUnused: "10%"},
	})

	var forget string
	for _, call := range resticCalls(t, callLog) {
		if strings.HasPrefix(call, "forget ") {
			forget = call
		}
	}
	if forget == "" {
		t.Fatal("no forget call")
	}
	if strings.Contains(forget, "--prune") || strings.Contains(forget, "--max-unused") {
		t.Errorf("forget = %q, want no --prune and no --max-unused with a separate prune schedule", forget)
	}
	for _, want := range []string{"--keep-daily 7", "--keep-within-daily 30d", "--keep-tag keep", "--tag policy:abc"} {
		if !strings.Contains(forget, want) {
			t.Errorf("forget = %q, want %q", forget, want)
		}
	}
	if final := reporter.statuses[len(reporter.statuses)-1]; final != "succeeded" {
		t.Errorf("final job status = %q, want succeeded", final)
	}
}

// TestExecuteRetention_PruneOnly: a prune job runs restic prune alone, with
// its --max-unused, and no forget.
func TestExecuteRetention_PruneOnly(t *testing.T) {
	script, callLog := fakeResticLogging(t, "0")
	reporter := runRetentionJob(t, script, retentionSweepPayload{
		Destination:  testDest,
		RepoPassword: "pw",
		Prune:        &retention.Prune{Separate: true, MaxUnused: "10%"},
		PruneOnly:    true,
	})

	calls := resticCalls(t, callLog)
	if !slices.Contains(calls, "prune --max-unused 10%") {
		t.Errorf("restic calls = %q, want prune --max-unused 10%%", calls)
	}
	for _, call := range calls {
		if strings.HasPrefix(call, "forget") {
			t.Errorf("a prune job ran %q", call)
		}
	}
	if len(reporter.retentionResults) != 0 {
		t.Errorf("retention tag results = %+v, want none for a prune job", reporter.retentionResults)
	}
	if got := reporter.destResults["dest-1"].status; got != "succeeded" {
		t.Errorf("destination status = %q, want succeeded", got)
	}
	if final := reporter.statuses[len(reporter.statuses)-1]; final != "succeeded" {
		t.Errorf("final job status = %q, want succeeded", final)
	}
}

func TestExecuteRetention_PruneOnlyFailure(t *testing.T) {
	script, _ := fakeResticLogging(t, "1")
	reporter := runRetentionJob(t, script, retentionSweepPayload{
		Destination: testDest, RepoPassword: "pw", Prune: &retention.Prune{Separate: true}, PruneOnly: true,
	})
	if got := reporter.destResults["dest-1"]; got.status != "failed" || !strings.Contains(got.errMsg, "prune") {
		t.Errorf("destination result = %+v, want failed naming the prune", got)
	}
	if final := reporter.statuses[len(reporter.statuses)-1]; final != "failed" {
		t.Errorf("final job status = %q, want failed", final)
	}
}

// TestRetentionOptionsPayloadContract decodes the golden retention sweep and
// prune payloads the server test pins, refusing fields the agent would
// ignore.
func TestRetentionOptionsPayloadContract(t *testing.T) {
	for _, file := range []string{"retention_options.json", "prune.json"} {
		raw, err := os.ReadFile("../../../shared/testdata/contract/" + file)
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var p retentionSweepPayload
		if err := dec.Decode(&p); err != nil {
			t.Fatalf("%s: agent cannot decode the server payload: %v", file, err)
		}
		if p.Prune == nil || p.Prune.MaxUnused == "" || !p.Prune.Separate {
			t.Errorf("%s: prune options not decoded: %+v", file, p.Prune)
		}
		if err := p.Retention.Validate(); err != nil {
			t.Errorf("%s: golden options do not validate: %v", file, err)
		}
		switch file {
		case "retention_options.json":
			o := p.Retention.Options
			if p.PruneOnly || o.Within == "" || o.WithinHourly == "" || o.WithinDaily == "" || o.WithinWeekly == "" ||
				o.WithinMonthly == "" || o.WithinYearly == "" || len(o.KeepTags) == 0 || len(p.Tags) == 0 {
				t.Errorf("%s: sweep not decoded: %+v", file, p)
			}
		case "prune.json":
			if !p.PruneOnly || len(p.Tags) != 0 || p.RepoPassword == "" || p.Destination.RepoURL == "" {
				t.Errorf("%s: prune job not decoded: %+v", file, p)
			}
		}
	}
}
