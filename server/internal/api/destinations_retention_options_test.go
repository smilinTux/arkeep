package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// retentionOptionsResponse is what the tests read of a destination response.
type retentionOptionsResponse struct {
	RetentionEnabled          bool     `json:"retention_enabled"`
	RetentionWithin           string   `json:"retention_within"`
	RetentionWithinDaily      string   `json:"retention_within_daily"`
	RetentionKeepTags         []string `json:"retention_keep_tags"`
	PruneSchedule             string   `json:"prune_schedule"`
	PruneMaxUnused            string   `json:"prune_max_unused"`
	LastPruneAt               string   `json:"last_prune_at"`
	RetentionOptionsAvailable bool     `json:"retention_options_available"`
}

// maintenanceAgent creates an agent, with or without the retention options
// capability.
func maintenanceAgent(t *testing.T, e *testEnv, capable bool) *db.Agent {
	t.Helper()
	a := &db.Agent{Name: "maint", Status: "online", RetentionOptionsAvailable: capable}
	if err := e.deps.agents.Create(context.Background(), a); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	return a
}

func TestDestinationHandler_RetentionOptions_Create(t *testing.T) {
	create := func(e *testEnv, agentID string, extra map[string]any) *http.Response {
		body := map[string]any{
			"name": "d", "type": "local", "config": `{"path":"/tmp/r"}`,
			"retention_enabled": true, "retention_schedule": "0 2 * * *", "retention_agent_id": agentID,
		}
		for k, v := range extra {
			body[k] = v
		}
		return e.post(t, "/api/v1/destinations", e.adminToken(t), body)
	}

	t.Run("defaults keep today's behaviour", func(t *testing.T) {
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, false)
		resp := create(e, agent.ID.String(), map[string]any{"retention_daily": 7})
		assertStatus(t, resp, http.StatusCreated)
		var got retentionOptionsResponse
		decodeData(t, resp, &got)
		if got.RetentionWithin != "" || got.PruneSchedule != "" || got.PruneMaxUnused != "" ||
			got.RetentionKeepTags == nil || len(got.RetentionKeepTags) != 0 || got.RetentionOptionsAvailable {
			t.Errorf("response = %+v, want no options, keep tags [] and no capability", got)
		}
	})

	t.Run("stores every option on a capable agent", func(t *testing.T) {
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, true)
		resp := create(e, agent.ID.String(), map[string]any{
			"retention_within_daily": "30d", "retention_keep_tags": []string{"keep", "audit"},
			"prune_schedule": "0 4 * * 0", "prune_max_unused": "10%",
		})
		assertStatus(t, resp, http.StatusCreated)
		var got retentionOptionsResponse
		decodeData(t, resp, &got)
		if got.RetentionWithinDaily != "30d" || strings.Join(got.RetentionKeepTags, ",") != "keep,audit" ||
			got.PruneSchedule != "0 4 * * 0" || got.PruneMaxUnused != "10%" || !got.RetentionOptionsAvailable {
			t.Errorf("response = %+v", got)
		}
	})

	t.Run("a keep-within rule alone is enough to enable retention", func(t *testing.T) {
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, true)
		assertStatus(t, create(e, agent.ID.String(), map[string]any{"retention_within": "30d"}), http.StatusCreated)
	})

	t.Run("a keep tag alone is not", func(t *testing.T) {
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, true)
		assertStatus(t, create(e, agent.ID.String(), map[string]any{"retention_keep_tags": []string{"keep"}}), http.StatusBadRequest)
	})

	t.Run("refuses options an older agent would ignore", func(t *testing.T) {
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, false)
		resp := create(e, agent.ID.String(), map[string]any{"retention_daily": 7, "prune_schedule": "0 4 * * 0"})
		assertStatus(t, resp, http.StatusBadRequest)
	})

	t.Run("rejects invalid values", func(t *testing.T) {
		for name, extra := range map[string]map[string]any{
			"duration":       {"retention_within": "30 days"},
			"zero duration":  {"retention_within_yearly": "0y"},
			"tag with comma": {"retention_keep_tags": []string{"a,b"}},
			"prune schedule": {"prune_schedule": "every sunday"},
			"max unused":     {"prune_max_unused": "half"},
		} {
			t.Run(name, func(t *testing.T) {
				e := newTestEnv(t)
				agent := maintenanceAgent(t, e, true)
				extra["retention_daily"] = 7
				assertStatus(t, create(e, agent.ID.String(), extra), http.StatusBadRequest)
			})
		}
	})
}

func TestDestinationHandler_RetentionOptions_Update(t *testing.T) {
	setup := func(t *testing.T, capable bool) (*testEnv, *db.Destination) {
		t.Helper()
		e := newTestEnv(t)
		agent := maintenanceAgent(t, e, capable)
		dest := createDBDestination(t, e.deps, "d", "local")
		if err := e.deps.gdb.Model(&db.Destination{}).Where("id = ?", dest.ID).Updates(map[string]any{
			"retention_enabled": true, "retention_daily": 7, "retention_schedule": "0 2 * * *", "retention_agent_id": agent.ID,
		}).Error; err != nil {
			t.Fatalf("seed retention: %v", err)
		}
		return e, dest
	}

	t.Run("sets and clears options", func(t *testing.T) {
		e, dest := setup(t, true)
		path := "/api/v1/destinations/" + dest.ID.String()
		resp := e.patch(t, path, e.adminToken(t), map[string]any{
			"retention_within": "7d", "retention_keep_tags": []string{"keep"}, "prune_schedule": "0 4 * * 0",
		})
		assertStatus(t, resp, http.StatusOK)
		var got retentionOptionsResponse
		decodeData(t, resp, &got)
		if got.RetentionWithin != "7d" || len(got.RetentionKeepTags) != 1 || got.PruneSchedule != "0 4 * * 0" {
			t.Errorf("after set: %+v", got)
		}

		resp = e.patch(t, path, e.adminToken(t), map[string]any{
			"retention_within": "", "retention_keep_tags": []string{}, "prune_schedule": "",
		})
		assertStatus(t, resp, http.StatusOK)
		decodeData(t, resp, &got)
		if got.RetentionWithin != "" || len(got.RetentionKeepTags) != 0 || got.PruneSchedule != "" {
			t.Errorf("after clear: %+v", got)
		}
		var stored db.Destination
		if err := e.deps.gdb.First(&stored, "id = ?", dest.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.RetentionKeepTags != "[]" {
			t.Errorf("stored keep tags = %q, want []", stored.RetentionKeepTags)
		}
	})

	t.Run("refused on an older agent, but other edits still work", func(t *testing.T) {
		e, dest := setup(t, false)
		path := "/api/v1/destinations/" + dest.ID.String()
		resp := e.patch(t, path, e.adminToken(t), map[string]any{"prune_max_unused": "unlimited"})
		assertStatus(t, resp, http.StatusBadRequest)
		resp = e.patch(t, path, e.adminToken(t), map[string]any{"retention_daily": 14})
		assertStatus(t, resp, http.StatusOK)
	})

	t.Run("dropping the last keep count is fine when a keep-within rule is left", func(t *testing.T) {
		e, dest := setup(t, true)
		resp := e.patch(t, "/api/v1/destinations/"+dest.ID.String(), e.adminToken(t), map[string]any{
			"retention_daily": 0, "retention_within_daily": "14d",
		})
		assertStatus(t, resp, http.StatusOK)
	})

	t.Run("trigger prune needs a prune schedule", func(t *testing.T) {
		e, dest := setup(t, true)
		resp := e.post(t, "/api/v1/destinations/"+dest.ID.String()+"/trigger-prune", e.adminToken(t), nil)
		if resp.StatusCode != http.StatusConflict && resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 409 (or 503 without a prune scheduler)", resp.StatusCode)
		}
	})
}
