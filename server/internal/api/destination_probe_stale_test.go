package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// TestDestinationHandler_ProbeStale: a stored probe is marked stale only when
// what it tested changed (the destination's type, config or the credentials
// of its role), not on unrelated writes that move updated_at.
func TestDestinationHandler_ProbeStale(t *testing.T) {
	e := newTestEnv(t)
	dest := createDBDestination(t, e.deps, "local-dest", "local")
	dest.Config = `{"path":"/srv/backups"}`
	if err := e.deps.dests.Update(t.Context(), dest); err != nil {
		t.Fatalf("Update: %v", err)
	}
	stream := &fakeAgentStream{probeResult: []byte(`{"backend":"local","reachable":{"status":"allowed"}}`)}
	agentID := connectDBFakeAgent(t, e, stream)
	token := e.adminToken(t)
	probeURL := "/api/v1/destinations/" + dest.ID.String() + "/probe"

	stale := func(t *testing.T) map[string]bool {
		t.Helper()
		var detail struct {
			ProbeResults map[string]struct {
				Stale       bool   `json:"stale"`
				Fingerprint string `json:"fingerprint"`
			} `json:"probe_results"`
		}
		decodeData(t, e.get(t, "/api/v1/destinations/"+dest.ID.String(), token), &detail)
		out := map[string]bool{}
		for role, r := range detail.ProbeResults {
			if r.Fingerprint != "" {
				t.Errorf("the API returns the stored fingerprint of %s", role)
			}
			out[role] = r.Stale
		}
		return out
	}
	edit := func(t *testing.T, mutate func(*db.Destination)) {
		t.Helper()
		d, err := e.deps.dests.GetByID(t.Context(), dest.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		mutate(d)
		if err := e.deps.dests.Update(t.Context(), d); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}

	assertStatus(t, e.post(t, probeURL, token, map[string]string{"agent_id": agentID, "role": "backup"}), http.StatusOK)
	if got := stale(t); got["backup"] {
		t.Fatalf("fresh probe is stale: %v", got)
	}

	// Unrelated writes: the other role's probe, a rename, retention
	// settings, the repository size. updated_at moves, the probe stays valid.
	assertStatus(t, e.post(t, probeURL, token, map[string]string{"agent_id": agentID, "role": "maintenance"}), http.StatusOK)
	edit(t, func(d *db.Destination) {
		d.Name = "renamed"
		d.RetentionDaily = 7
		d.UpdatedAt = time.Now().Add(time.Hour)
	})
	if err := e.deps.dests.UpdateRepoSize(t.Context(), dest.ID, 1<<20, time.Now().UTC()); err != nil {
		t.Fatalf("UpdateRepoSize: %v", err)
	}
	if got := stale(t); got["backup"] || got["maintenance"] {
		t.Fatalf("probes stale after unrelated edits: %v", got)
	}

	// The same config saved in another key order is no change either.
	edit(t, func(d *db.Destination) { d.Config = `{ "path" : "/srv/backups" }` })
	if got := stale(t); got["backup"] {
		t.Fatalf("probe stale after re-saving the same config: %v", got)
	}

	// A new location: both roles probed the old one.
	edit(t, func(d *db.Destination) { d.Config = `{"path":"/srv/elsewhere"}` })
	if got := stale(t); !got["backup"] || !got["maintenance"] {
		t.Fatalf("probes not stale after a config change: %v", got)
	}

	// Probing again clears it; new credentials make it stale again.
	assertStatus(t, e.post(t, probeURL, token, map[string]string{"agent_id": agentID, "role": "backup"}), http.StatusOK)
	if got := stale(t); got["backup"] {
		t.Fatalf("probe stale right after probing again: %v", got)
	}
	edit(t, func(d *db.Destination) { d.Credentials = db.EncryptedString(`{"bucket":"other"}`) })
	if got := stale(t); !got["backup"] {
		t.Fatalf("probe not stale after a credentials change: %v", got)
	}
}

func TestProbeFingerprint(t *testing.T) {
	dest := &db.Destination{Type: "s3", Config: `{"endpoint":"s3.example.com","bucket":"b"}`,
		Credentials: db.EncryptedString(`{"access_key_id":"AKIDEXAMPLE","secret_access_key":"very-secret-value"}`)}

	fp := probeFingerprint(dest, "backup")
	if !strings.HasPrefix(fp, "v1:") || strings.Contains(fp, "AKIDEXAMPLE") || strings.Contains(fp, "very-secret-value") {
		t.Fatalf("fingerprint = %q", fp)
	}
	if fp == probeFingerprint(dest, "backup") {
		t.Error("two fingerprints of the same target share their salt")
	}
	if probeStale(dest, "backup", fp, "") {
		t.Error("fingerprint does not match its own target")
	}
	changed := *dest
	changed.Type = "rest"
	if !probeStale(&changed, "backup", fp, "") {
		t.Error("a type change is not seen")
	}

	// Records stored before fingerprints fall back to the edit time.
	dest.UpdatedAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if !probeStale(dest, "backup", "", "2026-12-01T09:00:00Z") {
		t.Error("legacy record probed before the last edit is not stale")
	}
	if probeStale(dest, "backup", "", "2026-12-01T11:00:00Z") {
		t.Error("legacy record probed after the last edit is stale")
	}
}
