package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

func TestSnapshotHandler_Pin(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	agent := &db.Agent{Name: "maint", Status: "online", RepositoryRetentionAvailable: true}
	if err := e.deps.agents.Create(ctx, agent); err != nil {
		t.Fatal(err)
	}
	dest := &db.Destination{Name: "nas", Type: "local", Config: `{"path":"/r"}`, Enabled: true, RetentionEnabled: true,
		RetentionDaily: 7, RetentionSchedule: "0 2 * * *", RetentionAgentID: &agent.ID, RepoPassword: "pw"}
	if err := e.deps.dests.Create(ctx, dest); err != nil {
		t.Fatal(err)
	}
	resticID := strings.Repeat("ab", 32)
	for i, id := range []string{resticID, strings.Repeat("cd", 32)} {
		if err := e.deps.snaps.Create(ctx, &db.Snapshot{DestinationID: dest.ID, SnapshotID: id, SnapshotAt: time.Now().UTC().Add(-time.Duration(i) * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	type snapshot struct {
		ID  string `json:"id"`
		Pin *struct {
			At   string `json:"at"`
			By   string `json:"by"`
			Note string `json:"note"`
		} `json:"pin"`
	}
	list := func(query string) []snapshot {
		t.Helper()
		resp := e.get(t, "/api/v1/snapshots"+query, e.userToken(t))
		assertStatus(t, resp, http.StatusOK)
		var out struct {
			Items []snapshot `json:"items"`
		}
		decodeData(t, resp, &out)
		return out.Items
	}
	all := list("")
	if len(all) != 2 || all[0].Pin != nil {
		t.Fatalf("snapshots = %+v, want 2 without a pin", all)
	}
	path := "/api/v1/snapshots/" + all[0].ID
	admin := e.adminToken(t)
	body := map[string]string{"note": "  before the upgrade "}

	assertStatus(t, e.doJSON(t, http.MethodPut, path+"/pin", e.userToken(t), body), http.StatusForbidden)
	assertStatus(t, e.doJSON(t, http.MethodPut, path+"/pin", admin, map[string]string{"note": strings.Repeat("é", maxPinNote+1)}), http.StatusBadRequest)
	assertStatus(t, e.doJSON(t, http.MethodPut, "/api/v1/snapshots/00000000-0000-0000-0000-000000000001/pin", admin, body), http.StatusNotFound)

	// The maintenance agent would ignore the pin: refused, and not left behind.
	assertStatus(t, e.doJSON(t, http.MethodPut, path+"/pin", admin, body), http.StatusConflict)
	agent.SnapshotPinsAvailable = true
	if err := e.deps.agents.Update(ctx, agent); err != nil {
		t.Fatal(err)
	}
	// So is one while a sweep runs, which does not know it.
	sweep := &db.Job{AgentID: agent.ID, Type: "retention", Status: "running"}
	if err := e.deps.jobs.Create(ctx, sweep); err != nil {
		t.Fatal(err)
	}
	if err := e.deps.jobs.CreateDestination(ctx, &db.JobDestination{JobID: sweep.ID, DestinationID: dest.ID, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.doJSON(t, http.MethodPut, path+"/pin", admin, body), http.StatusConflict)
	if got := list("?pinned=true"); len(got) != 0 {
		t.Fatalf("pinned after two refusals = %+v, want none", got)
	}
	if err := e.deps.jobs.UpdateStatus(ctx, sweep.ID, "succeeded", nil, nil, ""); err != nil {
		t.Fatal(err)
	}

	resp := e.doJSON(t, http.MethodPut, path+"/pin", admin, body)
	assertStatus(t, resp, http.StatusOK)
	var got snapshot
	decodeData(t, resp, &got)
	if got.Pin == nil || got.Pin.Note != "before the upgrade" || got.Pin.By == "" || got.Pin.At == "" {
		t.Fatalf("pin = %+v, want the note, who and when", got.Pin)
	}
	first := *got.Pin
	assertStatus(t, e.doJSON(t, http.MethodPut, path+"/pin", admin, map[string]string{"note": "keep"}), http.StatusOK)
	pinned := list("?pinned=true")
	if len(pinned) != 1 || pinned[0].ID != all[0].ID || pinned[0].Pin.Note != "keep" || pinned[0].Pin.At != first.At || pinned[0].Pin.By != first.By {
		t.Errorf("pinned = %+v, want one with the new note, same time and person", pinned)
	}
	assertStatus(t, e.get(t, "/api/v1/snapshots?pinned=maybe", admin), http.StatusBadRequest)

	// The preview of a repository-wide sweep knows it too.
	stream := &fakeAgentStream{mgr: e.mgr, agentID: agent.ID.String(), preview: &proto.ForgetPreviewReport{}}
	e.mgr.Register(stream.agentID, "h", false, stream)
	assertStatus(t, e.post(t, "/api/v1/destinations/"+dest.ID.String()+"/retention-scope/preview", admin, map[string]any{"group_by": "host,paths"}), http.StatusOK)
	var payload forgetPreviewPayload
	if sent := stream.assignments(); len(sent) != 1 {
		t.Fatalf("%d assignments, want 1", len(sent))
	} else if err := json.Unmarshal(sent[0].Payload, &payload); err != nil || len(payload.Retention.Pinned) != 1 || payload.Retention.Pinned[0] != resticID {
		t.Errorf("preview payload pinned = %v (%v), want the snapshot", payload.Retention.Pinned, err)
	}

	// Its record stays while it is pinned.
	assertStatus(t, e.del(t, path, admin), http.StatusConflict)
	for range 2 { // the second time changes nothing and is not audited
		resp := e.del(t, path+"/pin", admin)
		assertStatus(t, resp, http.StatusOK)
		var got snapshot
		decodeData(t, resp, &got)
		if got.Pin != nil {
			t.Errorf("pin after unpinning = %+v", got.Pin)
		}
	}
	for action, want := range map[string]int64{"snapshot.pin": 2, "snapshot.unpin": 1} {
		if n := auditCount(t, e, action, all[0].ID); int64(n) != want {
			t.Errorf("%s audit entries = %d, want %d", action, n, want)
		}
	}
	assertStatus(t, e.del(t, path, admin), http.StatusNoContent)
}
