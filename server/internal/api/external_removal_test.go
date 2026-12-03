package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// externalRemovalResponse is the part of a destination response the external
// removal alert adds.
type externalRemovalResponse struct {
	ID                    string `json:"id"`
	ExternalRemovalAt     string `json:"external_removal_at"`
	ExternalPruneExpected bool   `json:"external_prune_expected"`
}

func auditCount(t *testing.T, e *testEnv, action, resourceID string) int {
	t.Helper()
	logs, _, err := e.deps.audit.List(context.Background(), repositories.AuditFilter{}, repositories.ListOptions{Limit: 50})
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	n := 0
	for _, l := range logs {
		if l.Action == action && l.ResourceID == resourceID {
			n++
		}
	}
	return n
}

func TestDestinationHandler_AcknowledgeExternalRemoval(t *testing.T) {
	t.Run("clears the alert and records it in the audit log", func(t *testing.T) {
		e := newTestEnv(t)
		ctx := context.Background()
		d := createInitializedLocalDestination(t, e, "/mnt/usb")
		raised := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
		if _, err := e.deps.dests.SetExternalRemovalAt(ctx, d.ID, &raised); err != nil {
			t.Fatalf("SetExternalRemovalAt: %v", err)
		}

		resp := e.get(t, "/api/v1/destinations/"+d.ID.String(), e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var before externalRemovalResponse
		decodeData(t, resp, &before)
		if before.ExternalRemovalAt != "2026-12-01T03:00:00Z" {
			t.Fatalf("external_removal_at = %q, want the alert time", before.ExternalRemovalAt)
		}

		path := "/api/v1/destinations/" + d.ID.String() + "/external-removal/acknowledge"
		resp = e.post(t, path, e.adminToken(t), nil)
		assertStatus(t, resp, http.StatusOK)
		var after externalRemovalResponse
		decodeData(t, resp, &after)
		if after.ExternalRemovalAt != "" {
			t.Errorf("external_removal_at = %q after the acknowledgement, want empty", after.ExternalRemovalAt)
		}
		got, err := e.deps.dests.GetByID(ctx, d.ID)
		if err != nil || got.ExternalRemovalAt != nil {
			t.Fatalf("stored alert = %v, %v; want cleared", got.ExternalRemovalAt, err)
		}
		if n := auditCount(t, e, "destination.external_removal_acknowledge", d.ID.String()); n != 1 {
			t.Errorf("audit entries = %d, want 1", n)
		}

		// Acknowledging again is a no-op, and not audited twice.
		resp = e.post(t, path, e.adminToken(t), nil)
		assertStatus(t, resp, http.StatusOK)
		_ = resp.Body.Close()
		if n := auditCount(t, e, "destination.external_removal_acknowledge", d.ID.String()); n != 1 {
			t.Errorf("audit entries after a second acknowledgement = %d, want 1", n)
		}
	})

	t.Run("returns 404 for an unknown destination", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.post(t, "/api/v1/destinations/00000000-0000-0000-0000-000000000001/external-removal/acknowledge", e.adminToken(t), nil)
		assertStatus(t, resp, http.StatusNotFound)
	})
}

func TestDestinationHandler_ExternalPruneExpected(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	resp := e.post(t, "/api/v1/destinations", e.adminToken(t), map[string]any{
		"name": "rest", "type": "local", "config": `{"path":"/srv/restic"}`,
		"external_prune_expected": true,
	})
	assertStatus(t, resp, http.StatusCreated)
	var created externalRemovalResponse
	decodeData(t, resp, &created)
	if !created.ExternalPruneExpected {
		t.Fatal("external_prune_expected = false in the create response, want true")
	}
	stored := func() bool {
		t.Helper()
		got, _, err := e.deps.dests.List(ctx, repositories.ListOptions{Limit: 10})
		if err != nil || len(got) != 1 {
			t.Fatalf("list destinations = %v, %v", got, err)
		}
		return got[0].ExternalPruneExpected
	}
	if !stored() {
		t.Fatal("stored external_prune_expected = false, want true")
	}

	resp = e.patch(t, "/api/v1/destinations/"+created.ID, e.adminToken(t), map[string]any{"external_prune_expected": false})
	assertStatus(t, resp, http.StatusOK)
	var updated externalRemovalResponse
	decodeData(t, resp, &updated)
	if updated.ExternalPruneExpected || stored() {
		t.Errorf("external_prune_expected after the update = %v (stored %v), want false", updated.ExternalPruneExpected, stored())
	}

	// A PATCH that leaves it out keeps it.
	resp = e.patch(t, "/api/v1/destinations/"+created.ID, e.adminToken(t), map[string]any{"external_prune_expected": true})
	assertStatus(t, resp, http.StatusOK)
	_ = resp.Body.Close()
	resp = e.patch(t, "/api/v1/destinations/"+created.ID, e.adminToken(t), map[string]any{"name": "rest-renamed"})
	assertStatus(t, resp, http.StatusOK)
	_ = resp.Body.Close()
	if !stored() {
		t.Error("a PATCH without external_prune_expected cleared it")
	}
}
