package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// runOnlySelfBackup starts a job on TriggerNow and refuses the rest.
type runOnlySelfBackup struct{ job *db.Job }

var errNotInRunTest = errors.New("not used in this test")

func (runOnlySelfBackup) Status(context.Context) (selfbackup.Status, error) {
	return selfbackup.Status{}, errNotInRunTest
}
func (runOnlySelfBackup) Reload(context.Context) error { return nil }
func (f runOnlySelfBackup) TriggerNow(context.Context, string) (*db.Job, error) {
	return f.job, nil
}
func (runOnlySelfBackup) EnsureKey(context.Context) (selfbackup.Keyring, error) {
	return nil, errNotInRunTest
}
func (runOnlySelfBackup) RotateKey(context.Context) (selfbackup.Keyring, error) {
	return nil, errNotInRunTest
}
func (runOnlySelfBackup) RetireKey(context.Context, string, bool) (selfbackup.Keyring, error) {
	return nil, errNotInRunTest
}

// TestSelfBackupHandler_RunAnswersInData checks that run now answers its job
// in the data envelope, as the other run-now endpoints do.
func TestSelfBackupHandler_RunAnswersInData(t *testing.T) {
	job := &db.Job{ID: uuid.New(), Status: "pending"}
	e := newTestEnvWithConfig(t, func(c *RouterConfig) { c.SelfBackup = runOnlySelfBackup{job} })
	resp := e.doJSON(t, http.MethodPost, "/api/v1/settings/self-backup/run", e.adminToken(t), map[string]any{})
	assertStatus(t, resp, http.StatusAccepted)
	var data struct {
		JobID  string `json:"job_id"`
		Status string `json:"status"`
	}
	decodeData(t, resp, &data)
	if data.JobID != job.ID.String() || data.Status != "pending" {
		t.Errorf("data = %+v, want job %s pending", data, job.ID)
	}
}
