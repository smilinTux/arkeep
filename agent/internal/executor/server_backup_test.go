package executor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/agent/internal/restic/restictest"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// archiveReporter is a fakeReporter that also serves the self-backup archive.
type archiveReporter struct {
	fakeReporter
	archive string
	err     error
	opened  []string
}

func (r *archiveReporter) OpenServerBackup(_ context.Context, jobID string) (io.ReadCloser, error) {
	r.opened = append(r.opened, jobID)
	if r.err != nil {
		return nil, r.err
	}
	return io.NopCloser(strings.NewReader(r.archive)), nil
}

func serverBackupJob(t *testing.T, repoURL, password string) JobAssignment {
	t.Helper()
	raw, err := json.Marshal(serverBackupPayload{
		Destination:  destinationPayload{DestinationID: "dest-1", Type: "local", RepoURL: repoURL},
		RepoPassword: password,
		Tag:          "arkeep:server-self-backup",
		KeyTag:       "arkeep:server-key:0123456789abcdef",
		Filename:     "arkeep-server.tar",
		KeepLast:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return JobAssignment{JobID: "job-1", Type: proto.JobType_JOB_TYPE_SERVER_BACKUP, Payload: raw}
}

// TestExecuteServerBackup runs two self-backups into a real local repository:
// each fetches the archive of its own job, stores it under the tag, reports
// the snapshot, and keep-last 1 leaves only the newest.
func TestExecuteServerBackup(t *testing.T) {
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	e := New(w, nil, nil, zap.NewNop(), "", "test-host")

	for _, body := range []string{"first archive", "second archive"} {
		r := &archiveReporter{archive: body}
		e.execute(context.Background(), serverBackupJob(t, dest.RepoURL, dest.Password), fakeSink{}, r)

		if got := r.statuses[len(r.statuses)-1]; got != "succeeded" {
			t.Fatalf("final status = %s (%s), want succeeded", got, r.lastMsg)
		}
		if len(r.opened) != 1 || r.opened[0] != "job-1" {
			t.Errorf("opened = %v, want the job's own archive once", r.opened)
		}
		if res := r.destResults["dest-1"]; res.status != "succeeded" || r.snapshotIDs["dest-1"] == "" {
			t.Errorf("destination result = %+v, snapshot %q", res, r.snapshotIDs["dest-1"])
		}
	}

	snaps, err := w.Snapshots(context.Background(), dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 {
		t.Fatalf("%d snapshots after keep-last 1, want 1", len(snaps))
	}
	if got := strings.Join(snaps[0].Tags, ","); got != "arkeep:server-key:0123456789abcdef,arkeep:server-self-backup" && got != "arkeep:server-self-backup,arkeep:server-key:0123456789abcdef" {
		t.Errorf("snapshot tags = %v, want the self-backup tag and the key tag", snaps[0].Tags)
	}
	var out strings.Builder
	if err := w.Dump(context.Background(), dest, snaps[0].ID, "/arkeep-server.tar", false, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "second archive" {
		t.Errorf("kept %q, want the newest archive", out.String())
	}
}

func TestExecuteServerBackup_Failures(t *testing.T) {
	w := restictest.Wrapper(t)
	dest := restictest.NewInitializedLocalRepo(t)
	e := New(w, nil, nil, zap.NewNop(), "", "test-host")

	t.Run("archive cannot be fetched", func(t *testing.T) {
		r := &archiveReporter{err: errors.New("permission denied")}
		e.execute(context.Background(), serverBackupJob(t, dest.RepoURL, dest.Password), fakeSink{}, r)
		if r.statuses[len(r.statuses)-1] != "failed" || !strings.Contains(r.lastMsg, "permission denied") {
			t.Errorf("status %v, message %q", r.statuses, r.lastMsg)
		}
		if r.destResults["dest-1"].status != "failed" {
			t.Errorf("destination result = %+v", r.destResults["dest-1"])
		}
	})

	t.Run("reporter cannot fetch archives", func(t *testing.T) {
		r := &fakeReporter{}
		e.execute(context.Background(), serverBackupJob(t, dest.RepoURL, dest.Password), fakeSink{}, r)
		if r.statuses[len(r.statuses)-1] != "failed" {
			t.Errorf("status %v", r.statuses)
		}
	})

	t.Run("wrong repository password", func(t *testing.T) {
		r := &archiveReporter{archive: "x"}
		e.execute(context.Background(), serverBackupJob(t, dest.RepoURL, "not-the-password"), fakeSink{}, r)
		if r.statuses[len(r.statuses)-1] != "failed" {
			t.Errorf("status %v (%s)", r.statuses, r.lastMsg)
		}
	})
}
