package integration_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/arkeep-io/arkeep/server/internal/jobprogress"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// TestStreamLogs_RecordsJobProgress checks that the restic status events an
// agent streams in a job's log are kept as the job's progress for the job
// lists (with the destination being written and restic's estimate), stay out
// of the stored log, and are forgotten once the log stream closes.
func TestStreamLogs_RecordsJobProgress(t *testing.T) {
	f := newReconcileFixture(t)
	ctx := context.Background()
	jobID := f.jobID.String()

	stream, err := f.agent.client.StreamLogs(ctx)
	if err != nil {
		t.Fatalf("StreamLogs: %v", err)
	}
	send := func(msg string) {
		t.Helper()
		if err := stream.Send(&proto.LogEntry{
			JobId:     jobID,
			AgentId:   f.agent.agentID,
			Level:     proto.LogLevel_LOG_LEVEL_INFO,
			Message:   msg,
			Timestamp: timestamppb.Now(),
		}); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	send("backup started")
	send(`{"message_type":"status","seconds_elapsed":3,"seconds_remaining":41,"percent_done":0.58,` +
		`"total_files":127,"files_done":123,"total_bytes":4200,"bytes_done":2436,` +
		`"current_files":["/data/a"],"destination_id":"` + f.destID.String() + `"}`)

	var got jobprogress.Progress
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		if got, ok = f.ts.progress.Get(jobID); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress recorded for the job")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got.DestinationID != f.destID.String() || got.PercentDone != 0.58 || got.BytesDone != 2436 ||
		got.TotalBytes != 4200 || got.FilesDone != 123 || got.TotalFiles != 127 || got.SecondsRemaining != 41 {
		t.Errorf("progress = %+v", got)
	}

	if _, err := stream.CloseAndRecv(); err != nil {
		t.Fatalf("close stream: %v", err)
	}
	if _, ok := f.ts.progress.Get(jobID); ok {
		t.Error("progress kept after the log stream closed")
	}

	logs, err := f.ts.jobRepo.GetLogs(ctx, f.jobID)
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}
	if len(logs) != 1 || logs[0].Message != "backup started" {
		t.Errorf("stored logs = %+v, want only the plain line", logs)
	}
}

// TestReportJobStatus_ForgetsProgressOfEndedJob checks that a job's progress
// is dropped as soon as the job reaches a terminal state, even while its log
// stream is still open.
func TestReportJobStatus_ForgetsProgressOfEndedJob(t *testing.T) {
	f := newReconcileFixture(t)
	jobID := f.jobID.String()
	f.ts.progress.Update(jobID, jobprogress.Progress{PercentDone: 0.5})

	f.agent.reportStatus(t, jobID, proto.JobStatus_JOB_STATUS_RUNNING)
	if _, ok := f.ts.progress.Get(jobID); !ok {
		t.Fatal("progress dropped while the job runs")
	}
	f.agent.reportStatus(t, jobID, proto.JobStatus_JOB_STATUS_COMPLETED)
	if _, ok := f.ts.progress.Get(jobID); ok {
		t.Error("progress kept after the job succeeded")
	}
}

// TestStreamLogs_StoresLinesOfARunningJob checks that the plain lines of a
// job's log are stored while the job runs, within a few seconds, although
// they are fewer than a batch: the restic events around them are not stored,
// and the GUI reloads a running job's log from the database.
func TestStreamLogs_StoresLinesOfARunningJob(t *testing.T) {
	f := newReconcileFixture(t)
	ctx := context.Background()

	stream, err := f.agent.client.StreamLogs(ctx)
	if err != nil {
		t.Fatalf("StreamLogs: %v", err)
	}
	t.Cleanup(func() { _, _ = stream.CloseAndRecv() })
	send := func(msg string) {
		t.Helper()
		if err := stream.Send(&proto.LogEntry{
			JobId: f.jobID.String(), AgentId: f.agent.agentID, Level: proto.LogLevel_LOG_LEVEL_INFO,
			Message: msg, Timestamp: timestamppb.Now(),
		}); err != nil {
			t.Fatalf("send: %v", err)
		}
	}

	send("backing up to destination " + f.destID.String())
	status := `{"message_type":"status","percent_done":0.1,"destination_id":"` + f.destID.String() + `"}`
	deadline := time.Now().Add(10 * time.Second)
	for {
		// restic keeps reporting while the line waits for its batch.
		send(status)
		logs, err := f.ts.jobRepo.GetLogs(ctx, f.jobID)
		if err != nil {
			t.Fatalf("GetLogs: %v", err)
		}
		if len(logs) == 1 {
			if logs[0].Message != "backing up to destination "+f.destID.String() {
				t.Errorf("stored %q", logs[0].Message)
			}
			return
		}
		if len(logs) > 1 {
			t.Fatalf("stored %d lines, want only the plain one", len(logs))
		}
		if time.Now().After(deadline) {
			t.Fatal("the line of the running job was not stored")
		}
		time.Sleep(200 * time.Millisecond)
	}
}
