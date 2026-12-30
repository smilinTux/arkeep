package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

func TestSnapshotHandler_AcceptUnusual(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	d := createInitializedLocalDestination(t, e, "/mnt/usb")
	agent := &db.Agent{Name: "web-01"}
	if err := e.deps.agents.Create(ctx, agent); err != nil {
		t.Fatal(err)
	}
	policy := &db.Policy{Name: "nightly", AgentID: agent.ID, Schedule: "0 3 * * *", Enabled: true, Sources: `["/data"]`}
	if err := e.deps.policies.Create(ctx, policy); err != nil {
		t.Fatal(err)
	}
	s := &db.Snapshot{PolicyID: &policy.ID, DestinationID: d.ID, SnapshotID: "abcd", SnapshotAt: time.Now().UTC(), Sources: `["/data"]`,
		Unusual: `{"reasons":["files_missing"],"files":0,"usual_files":1000}`}
	if err := e.deps.snaps.Create(ctx, s); err != nil {
		t.Fatal(err)
	}

	type found struct {
		SnapshotID string   `json:"snapshot_id"`
		Reasons    []string `json:"reasons"`
		UsualFiles int64    `json:"usual_files"`
		AcceptedAt *string  `json:"accepted_at"`
	}
	// health returns the policy's verdict and what is unusual about it.
	health := func() (string, *found) {
		t.Helper()
		resp := e.get(t, "/api/v1/dashboard/health", e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var h struct {
			Machines []struct {
				Policies []struct {
					Health  string `json:"health"`
					Unusual *found `json:"unusual"`
				} `json:"policies"`
			} `json:"machines"`
		}
		decodeData(t, resp, &h)
		return h.Machines[0].Policies[0].Health, h.Machines[0].Policies[0].Unusual
	}
	if verdict, u := health(); verdict != "warning" || u == nil || u.SnapshotID != s.ID.String() || u.UsualFiles != 1000 {
		t.Fatalf("health = %q, %+v, want a warning about the snapshot", verdict, u)
	}

	path := "/api/v1/snapshots/" + s.ID.String()
	assertStatus(t, e.post(t, path+"/unusual/accept", e.userToken(t), nil), http.StatusForbidden)
	for range 2 { // the second time changes nothing and is not audited
		resp := e.post(t, path+"/unusual/accept", e.adminToken(t), nil)
		assertStatus(t, resp, http.StatusOK)
		var got struct {
			Unusual *found `json:"unusual"`
		}
		decodeData(t, resp, &got)
		if got.Unusual == nil || got.Unusual.AcceptedAt == nil || len(got.Unusual.Reasons) != 1 {
			t.Fatalf("unusual = %+v, want the finding, reviewed", got.Unusual)
		}
	}
	if n := auditCount(t, e, "snapshot.unusual_accept", s.ID.String()); n != 1 {
		t.Errorf("audit entries = %d, want 1", n)
	}
	if verdict, u := health(); verdict == "warning" || u != nil {
		t.Errorf("health after the review = %q, %+v", verdict, u)
	}
	// Two unusual snapshots in a row: the second is compared with the last
	// usual one, not with the first.
	end := time.Now().UTC()
	var made []*db.Snapshot
	for i, odd := range []string{"", s.Unusual, s.Unusual} {
		n := &db.Snapshot{PolicyID: &policy.ID, DestinationID: d.ID, SnapshotID: fmt.Sprintf("run%d", i), Sources: `["/data"]`,
			SnapshotAt: s.SnapshotAt.Add(time.Duration(i+1) * time.Hour), Unusual: odd, SnapshotSummary: db.SnapshotSummary{BackupEnd: &end}}
		if err := e.deps.snaps.Create(ctx, n); err != nil {
			t.Fatal(err)
		}
		made = append(made, n)
	}
	h := &SnapshotHandler{repo: e.deps.snaps}
	for _, state := range []string{"open", "reviewed"} {
		if base, err := h.defaultDiffBase(ctx, made[2]); err != nil || base.ID != made[0].ID {
			t.Errorf("%s: base of the second unusual snapshot = %+v (%v), want the usual one", state, base, err)
		}
		if _, err := e.deps.snaps.AcceptUnusual(ctx, made[2], end); err != nil {
			t.Fatal(err)
		}
	}
	if base, err := h.defaultDiffBase(ctx, made[0]); err != nil || base.ID != s.ID {
		t.Errorf("base of a usual snapshot = %+v (%v), want the one before it", base, err)
	}

	assertStatus(t, e.post(t, "/api/v1/snapshots/00000000-0000-0000-0000-000000000001/unusual/accept", e.adminToken(t), nil), http.StatusNotFound)
}
