package jobprogress

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name   string
		msg    string
		want   Progress
		wantOK bool
	}{
		{
			name: "backup status with the destination the agent adds",
			msg: `{"message_type":"status","seconds_elapsed":3,"seconds_remaining":41,"percent_done":0.58,` +
				`"total_files":127,"files_done":123,"total_bytes":4200,"bytes_done":2436,` +
				`"current_files":["/srv/a"],"destination_id":"d-1","source":"pg"}`,
			want: Progress{DestinationID: "d-1", Source: "pg", PercentDone: 0.58, BytesDone: 2436, TotalBytes: 4200,
				FilesDone: 123, TotalFiles: 127, SecondsElapsed: 3, SecondsRemaining: 41},
			wantOK: true,
		},
		{
			name:   "percent past 100 is capped",
			msg:    `{"message_type":"status","percent_done":1.07}`,
			want:   Progress{PercentDone: 1},
			wantOK: true,
		},
		{
			name:   "check phase with a count",
			msg:    `{"message_type":"check_status","phase":"data","done":3,"total":12,"unit":"packs"}`,
			want:   Progress{Phase: "data", PercentDone: 0.25},
			wantOK: true,
		},
		{
			name:   "check phase without a total",
			msg:    `{"message_type":"check_status","phase":"structure","done":0,"total":0}`,
			want:   Progress{Phase: "structure"},
			wantOK: true,
		},
		{name: "summary", msg: `{"message_type":"summary","snapshot_id":"abc"}`},
		{name: "error event", msg: `{"message_type":"error","error":{"message":"x"}}`},
		{name: "plain line", msg: "backup started"},
		{name: "broken JSON", msg: `{"message_type":"status"`},
		{name: "empty", msg: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Parse(tt.msg)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("Parse = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestTracker_PublishesAtMostOncePerInterval(t *testing.T) {
	now := time.Date(2026, 12, 3, 2, 53, 0, 0, time.UTC)
	tr := New(time.Second)
	tr.now = func() time.Time { return now }

	step := func(d time.Duration, p Progress) bool {
		t.Helper()
		now = now.Add(d)
		got, due := tr.Update("job-1", p)
		if !got.UpdatedAt.Equal(now) {
			t.Errorf("UpdatedAt = %v, want %v", got.UpdatedAt, now)
		}
		return due
	}

	if !step(0, Progress{DestinationID: "d-1", PercentDone: 0.1}) {
		t.Error("first progress of a job not due")
	}
	if step(300*time.Millisecond, Progress{DestinationID: "d-1", PercentDone: 0.2}) {
		t.Error("progress within the interval due")
	}
	if !step(700*time.Millisecond, Progress{DestinationID: "d-1", PercentDone: 0.3}) {
		t.Error("progress an interval after the last published not due")
	}
	if !step(100*time.Millisecond, Progress{DestinationID: "d-2", PercentDone: 0}) {
		t.Error("move to the next destination not due")
	}
	if !step(100*time.Millisecond, Progress{DestinationID: "d-2", Source: "pg"}) {
		t.Error("move to a command source not due")
	}

	// Get returns the latest progress, published or not.
	_ = step(100*time.Millisecond, Progress{DestinationID: "d-2", Source: "pg", PercentDone: 0.5})
	got, ok := tr.Get("job-1")
	if !ok || got.PercentDone != 0.5 {
		t.Errorf("Get = %+v, %v; want the last update", got, ok)
	}

	// Other jobs are counted on their own.
	if _, due := tr.Update("job-2", Progress{}); !due {
		t.Error("first progress of another job not due")
	}

	tr.Remove("job-1")
	if _, ok := tr.Get("job-1"); ok {
		t.Error("removed job still has progress")
	}
	if _, ok := tr.Get("job-2"); !ok {
		t.Error("Remove dropped another job")
	}
}

func TestTracker_Nil(t *testing.T) {
	var tr *Tracker
	if _, due := tr.Update("job-1", Progress{}); due {
		t.Error("nil tracker asked to publish")
	}
	if _, ok := tr.Get("job-1"); ok {
		t.Error("nil tracker has progress")
	}
	tr.Remove("job-1")
}

// TestParse_UploadEstimate checks that the upload estimate an agent adds to
// the status events of a throttled backup is kept for the job lists.
func TestParse_UploadEstimate(t *testing.T) {
	got, ok := Parse(`{"message_type":"status","percent_done":1,"total_bytes":30000000,"bytes_done":30000000,` +
		`"upload_estimate":{"limit_bytes_per_second":1048576,"total_bytes":30001384,"bytes_done":10485760,"seconds_remaining":19}}`)
	if !ok {
		t.Fatal("status event not parsed")
	}
	want := UploadEstimate{LimitBytesPerSecond: 1048576, TotalBytes: 30001384, BytesDone: 10485760, SecondsRemaining: 19}
	if got.UploadEstimate == nil || *got.UploadEstimate != want {
		t.Errorf("upload estimate = %+v, want %+v", got.UploadEstimate, want)
	}

	got, _ = Parse(`{"message_type":"status","percent_done":0.5}`)
	if got.UploadEstimate != nil {
		t.Errorf("upload estimate = %+v without one in the event", got.UploadEstimate)
	}
}
