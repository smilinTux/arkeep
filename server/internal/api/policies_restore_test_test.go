package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/restoretestscheduler"
	proto "github.com/arkeep-io/arkeep/shared/proto"
	"github.com/arkeep-io/arkeep/shared/restoretest"
)

// restoreTestView is what the API says about a policy's restore tests.
type restoreTestView struct {
	ID             string  `json:"id"`
	Mode           string  `json:"restore_test_mode"`
	Schedule       string  `json:"restore_test_schedule"`
	MaxBytes       int64   `json:"restore_test_max_bytes"`
	HealthcheckURL string  `json:"restore_test_healthcheck_url"`
	LastAt         *string `json:"last_restore_test_at"`
	LastStatus     string  `json:"last_restore_test_status"`
	LastPassedAt   *string `json:"last_restore_test_passed_at"`
	Overdue        bool    `json:"restore_test_overdue"`
	Destinations   []struct {
		LastAt       *string `json:"last_restore_test_at"`
		LastStatus   string  `json:"last_restore_test_status"`
		LastJobID    string  `json:"last_restore_test_job_id"`
		LastPassedAt *string `json:"last_restore_test_passed_at"`
	} `json:"destinations"`
}

func errorText(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body.Error.Message
}

func TestPolicyHandler_RestoreTestSettings(t *testing.T) {
	e := newTestEnv(t)
	agentID := createDBAgent(t, e.deps, "test-agent").ID.String()
	token := e.adminToken(t)
	create := func(settings map[string]any) *http.Response {
		t.Helper()
		body := map[string]any{
			"name": "nightly", "agent_id": agentID, "schedule": "@daily", "repo_password": "supersecret",
			"sources": `[{"type":"directory","path":"/data"}]`,
		}
		maps.Copy(body, settings)
		return e.post(t, "/api/v1/policies", token, body)
	}
	check := func(step string, got restoreTestView, mode, schedule string, maxBytes int64, url string) {
		t.Helper()
		if got.Mode != mode || got.Schedule != schedule || got.MaxBytes != maxBytes || got.HealthcheckURL != url {
			t.Errorf("%s: %q %q %d %q, want %q %q %d %q", step, got.Mode, got.Schedule, got.MaxBytes, got.HealthcheckURL, mode, schedule, maxBytes, url)
		}
	}
	const pingURL = "https://hc-ping.com/11111111-2222-3333-4444-555555555555"

	var omitted, declined, on, updated, off restoreTestView
	resp := create(nil)
	assertStatus(t, resp, http.StatusCreated)
	decodeData(t, resp, &omitted)
	check("omitted", omitted, restoretest.ModeRestore, restoretestscheduler.DefaultSchedule, restoretest.DefaultMaxBytes, "")

	resp = create(map[string]any{"restore_test_mode": "off"})
	assertStatus(t, resp, http.StatusCreated)
	decodeData(t, resp, &declined)
	check("declined", declined, restoretest.ModeOff, "", restoretest.DefaultMaxBytes, "")

	resp = create(map[string]any{"restore_test_mode": "restore"})
	assertStatus(t, resp, http.StatusCreated)
	decodeData(t, resp, &on)
	check("on without a schedule", on, restoretest.ModeRestore, restoretestscheduler.DefaultSchedule, restoretest.DefaultMaxBytes, "")

	path := "/api/v1/policies/" + on.ID
	resp = e.patch(t, path, token, map[string]any{
		"restore_test_mode": "restore_verify", "restore_test_schedule": "0 4 1 * *",
		"restore_test_max_bytes": restoretestscheduler.MinMaxBytes, "restore_test_healthcheck_url": pingURL,
	})
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &updated)
	check("updated", updated, restoretest.ModeRestoreVerify, "0 4 1 * *", restoretestscheduler.MinMaxBytes, pingURL)

	// An update that does not mention them leaves them alone, and turning the
	// tests off keeps the rest for when they are turned on again.
	resp = e.patch(t, path, token, map[string]any{"name": "renamed"})
	assertStatus(t, resp, http.StatusOK)
	resp = e.patch(t, path, token, map[string]any{"restore_test_mode": "off"})
	assertStatus(t, resp, http.StatusOK)
	resp = e.get(t, path, token)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &off)
	check("turned off", off, restoretest.ModeOff, "0 4 1 * *", restoretestscheduler.MinMaxBytes, pingURL)

	for name, settings := range map[string]map[string]any{
		"unknown mode":    {"restore_test_mode": "sometimes"},
		"empty mode":      {"restore_test_mode": ""},
		"bad schedule":    {"restore_test_mode": "restore", "restore_test_schedule": "weekly"},
		"limit too small": {"restore_test_max_bytes": restoretestscheduler.MinMaxBytes - 1},
		"limit too large": {"restore_test_max_bytes": restoretestscheduler.MaxMaxBytes + 1},
		"bad ping URL":    {"restore_test_healthcheck_url": "ftp://example.com/x"},
	} {
		t.Run(name, func(t *testing.T) {
			resp := create(settings)
			assertStatus(t, resp, http.StatusBadRequest)
			_ = resp.Body.Close()
			resp = e.patch(t, path, token, settings)
			assertStatus(t, resp, http.StatusBadRequest)
			_ = resp.Body.Close()
		})
	}
	resp = e.get(t, path, token)
	decodeData(t, resp, &off)
	check("after refused updates", off, restoretest.ModeOff, "0 4 1 * *", restoretestscheduler.MinMaxBytes, pingURL)
}

// acceptingStream is an agent connection that takes every assignment.
type acceptingStream struct {
	proto.AgentService_StreamJobsServer
}

func (acceptingStream) Send(*proto.JobAssignment) error { return nil }
func (acceptingStream) Context() context.Context        { return context.Background() }

// createRestoreTestPolicy creates a policy with restore tests on that backs up
// to two destinations, on an agent that is not connected. Only the first has a
// snapshot.
func createRestoreTestPolicy(t *testing.T, e *testEnv) (*db.Policy, []*db.Destination) {
	t.Helper()
	ctx := context.Background()
	agent := createDBAgent(t, e.deps, "web")
	agent.RestoreTestAvailable = true
	if err := e.deps.agents.Update(ctx, agent); err != nil {
		t.Fatalf("update agent: %v", err)
	}
	policy := createDBPolicy(t, e.deps, "nightly", agent.ID)
	policy.RestoreTestMode, policy.RestoreTestSchedule = restoretest.ModeRestore, "0 5 * * 0"
	if err := e.deps.policies.Update(ctx, policy); err != nil {
		t.Fatalf("update policy: %v", err)
	}
	dests := []*db.Destination{createDBDestination(t, e.deps, "nas", "local"), createDBDestination(t, e.deps, "usb", "local")}
	for i, d := range dests {
		if err := e.deps.policies.AddDestination(ctx, &db.PolicyDestination{PolicyID: policy.ID, DestinationID: d.ID, Priority: i}); err != nil {
			t.Fatalf("attach destination: %v", err)
		}
	}
	if err := e.deps.snaps.Create(ctx, &db.Snapshot{
		PolicyID: &policy.ID, DestinationID: dests[0].ID, SnapshotID: "abc", SnapshotAt: time.Now().UTC(), Tags: "[]", Sources: "[]",
	}); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	return policy, dests
}

func TestPolicyHandler_TriggerRestoreTest(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	token := e.adminToken(t)
	policy, dests := createRestoreTestPolicy(t, e)
	path := "/api/v1/policies/" + policy.ID.String() + "/trigger-restore-test"

	resp := e.post(t, path, token, nil)
	assertStatus(t, resp, http.StatusConflict)
	if msg := errorText(t, resp); !strings.Contains(msg, `nas: agent "web" is not connected`) {
		t.Errorf("message with the agent offline = %q, want the reason", msg)
	}

	var agent struct {
		RestoreTestAvailable bool `json:"restore_test_available"`
	}
	resp = e.get(t, "/api/v1/agents/"+policy.AgentID.String(), token)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &agent)
	if !agent.RestoreTestAvailable {
		t.Error("restore_test_available = false for an agent that supports restore tests")
	}

	e.mgr.Register(policy.AgentID.String(), "host", false, acceptingStream{})
	resp = e.post(t, path, token, nil)
	assertStatus(t, resp, http.StatusOK)
	var data struct {
		Jobs []struct {
			DestinationID   string `json:"destination_id"`
			DestinationName string `json:"destination_name"`
			JobID           string `json:"job_id"`
		} `json:"jobs"`
		Skipped []struct {
			DestinationID string `json:"destination_id"`
			Reason        string `json:"reason"`
		} `json:"skipped"`
	}
	decodeData(t, resp, &data)
	if len(data.Jobs) != 1 || data.Jobs[0].DestinationID != dests[0].ID.String() || data.Jobs[0].DestinationName != "nas" {
		t.Fatalf("jobs = %+v, want one on nas", data.Jobs)
	}
	if len(data.Skipped) != 1 || data.Skipped[0].DestinationID != dests[1].ID.String() || !strings.Contains(data.Skipped[0].Reason, "no snapshot") {
		t.Errorf("skipped = %+v, want usb, which has no snapshot", data.Skipped)
	}

	// The job, once the agent reported.
	jobID := uuid.MustParse(data.Jobs[0].JobID)
	if err := e.deps.jobs.SetDestinationRestoreTest(ctx, jobID, dests[0].ID, restoretest.StatusSkippedSize, 3, 2048); err != nil {
		t.Fatalf("SetDestinationRestoreTest: %v", err)
	}
	var job struct {
		Type         string `json:"type"`
		Destinations []struct {
			RestoreTest *restoreTestResponse `json:"restore_test"`
		} `json:"destinations"`
	}
	resp = e.get(t, "/api/v1/jobs/"+jobID.String(), token)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &job)
	if job.Type != "restore_test" || len(job.Destinations) != 1 || job.Destinations[0].RestoreTest == nil ||
		*job.Destinations[0].RestoreTest != (restoreTestResponse{Status: "skipped_size", Files: 3, Bytes: 2048}) {
		t.Errorf("job = %+v, want its restore test result", job)
	}
	createDBJobWith(t, e.deps, "backup", "succeeded")
	var list struct {
		Total int64 `json:"total"`
	}
	resp = e.get(t, "/api/v1/jobs?type=restore_test", token)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &list)
	if list.Total != 1 {
		t.Errorf("jobs of type restore_test = %d, want 1", list.Total)
	}

	policy.RestoreTestMode = restoretest.ModeOff
	if err := e.deps.policies.Update(ctx, policy); err != nil {
		t.Fatalf("update policy: %v", err)
	}
	resp = e.post(t, path, token, nil)
	assertStatus(t, resp, http.StatusConflict)
	if msg := errorText(t, resp); msg != "Restore tests are off for this policy. Turn them on to run one." {
		t.Errorf("message with restore tests off = %q", msg)
	}

	resp = e.post(t, "/api/v1/policies/"+uuid.NewString()+"/trigger-restore-test", token, nil)
	assertStatus(t, resp, http.StatusNotFound)
	_ = resp.Body.Close()
}

// TestPolicyHandler_RestoreTestResults: a policy and the list say when its
// backups were last proven to restore, and whether that is too long ago.
func TestPolicyHandler_RestoreTestResults(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	token := e.adminToken(t)
	policy, dests := createRestoreTestPolicy(t, e)
	now := time.Now().UTC().Truncate(time.Second)
	record := func(d *db.Destination, status string, at time.Time) uuid.UUID {
		t.Helper()
		jobID := uuid.New()
		if ok, err := e.deps.policies.RecordRestoreTest(ctx, policy.ID, d.ID, jobID, status, 0, at); err != nil || !ok {
			t.Fatalf("RecordRestoreTest = %v, %v", ok, err)
		}
		return jobID
	}
	read := func() (single, listed restoreTestView) {
		t.Helper()
		resp := e.get(t, "/api/v1/policies/"+policy.ID.String(), token)
		assertStatus(t, resp, http.StatusOK)
		decodeData(t, resp, &single)
		var list struct {
			Items []restoreTestView `json:"items"`
		}
		resp = e.get(t, "/api/v1/policies", token)
		assertStatus(t, resp, http.StatusOK)
		decodeData(t, resp, &list)
		if len(list.Items) != 1 {
			t.Fatalf("list = %+v, want one policy", list.Items)
		}
		return single, list.Items[0]
	}
	check := func(step, status string, testedAt, passedAt *time.Time, overdue bool) restoreTestView {
		t.Helper()
		single, listed := read()
		for name, v := range map[string]restoreTestView{"policy": single, "list": listed} {
			if v.LastStatus != status || v.Overdue != overdue || !equalOptional(v.LastAt, formatOptionalTime(testedAt)) ||
				!equalOptional(v.LastPassedAt, formatOptionalTime(passedAt)) {
				t.Errorf("%s, %s = %+v, want %q, tested %v, passed %v, overdue %v", step, name, v, status, testedAt, passedAt, overdue)
			}
		}
		return single
	}

	check("never tested", "", nil, nil, false)

	old, recent := now.AddDate(0, 0, -30), now.AddDate(0, 0, -5)
	record(dests[0], restoretest.StatusPassed, recent)
	jobID := record(dests[1], restoretest.StatusPassed, recent)
	single := check("both passed", restoretest.StatusPassed, &recent, &recent, false)
	if len(single.Destinations) != 2 || single.Destinations[1].LastStatus != restoretest.StatusPassed ||
		single.Destinations[1].LastJobID != jobID.String() || single.Destinations[1].LastAt == nil || single.Destinations[1].LastPassedAt == nil {
		t.Errorf("destinations = %+v, want the last test of each", single.Destinations)
	}

	// Weekly tests: a month without one that passed is too long.
	record(dests[0], restoretest.StatusPassed, old)
	record(dests[0], restoretest.StatusFailed, now)
	check("one failing for a month", restoretest.StatusFailed, &now, &old, true)

	policy.Enabled = false
	if err := e.deps.policies.Update(ctx, policy); err != nil {
		t.Fatalf("pause policy: %v", err)
	}
	check("paused", restoretest.StatusFailed, &now, &old, false)
}

func equalOptional(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}
