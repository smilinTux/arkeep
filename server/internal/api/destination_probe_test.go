package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

func TestDestinationHandler_Probe(t *testing.T) {
	probeURL := func(id string) string { return "/api/v1/destinations/" + id + "/probe" }

	t.Run("is admin only", func(t *testing.T) {
		e := newTestEnv(t)
		dest := createDBDestination(t, e.deps, "s3-dest", "s3")
		body := map[string]string{"agent_id": uuid.NewString()}
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), "", body), http.StatusUnauthorized)
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), e.userToken(t), body), http.StatusForbidden)
	})

	t.Run("validates the request", func(t *testing.T) {
		e := newTestEnv(t)
		dest := createDBDestination(t, e.deps, "s3-dest", "s3")
		agent := createDBAgent(t, e.deps, "probe-agent")
		token := e.adminToken(t)

		assertStatus(t, e.post(t, probeURL(uuid.NewString()), token, map[string]string{"agent_id": agent.ID.String()}), http.StatusNotFound)
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), token, map[string]string{}), http.StatusBadRequest)
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": "nope"}), http.StatusBadRequest)
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": agent.ID.String(), "role": "admin"}), http.StatusBadRequest)
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": uuid.NewString()}), http.StatusBadRequest)
		// A known agent that is offline.
		assertStatus(t, e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": agent.ID.String()}), http.StatusConflict)
	})

	t.Run("stores and returns the probe of each role", func(t *testing.T) {
		e := newTestEnv(t)
		dest := createDBDestination(t, e.deps, "local-dest", "local")
		dest.Config = `{"path":"/srv/backups"}`
		if err := e.deps.dests.Update(t.Context(), dest); err != nil {
			t.Fatalf("Update: %v", err)
		}
		stream := &fakeAgentStream{probeResult: []byte(`{"backend":"local","reachable":{"status":"allowed"},"write":{"status":"denied","detail":"read-only file system"}}`)}
		agentID := connectDBFakeAgent(t, e, stream)
		token := e.adminToken(t)

		resp := e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": agentID})
		assertStatus(t, resp, http.StatusOK)
		var got struct {
			Role      string `json:"role"`
			AgentID   string `json:"agent_id"`
			AgentName string `json:"agent_name"`
			ProbedAt  string `json:"probed_at"`
			Result    struct {
				Backend string `json:"backend"`
				Write   struct {
					Status string `json:"status"`
					Detail string `json:"detail"`
				} `json:"write"`
			} `json:"result"`
		}
		decodeData(t, resp, &got)
		if got.Role != "backup" || got.AgentID != agentID || got.AgentName == "" || got.ProbedAt == "" ||
			got.Result.Backend != "local" || got.Result.Write.Status != "denied" {
			t.Errorf("response = %+v", got)
		}

		// The agent got the destination as a job reaches it, and no
		// repository password.
		sent := stream.assignments()
		if len(sent) != 1 || sent[0].Type != proto.JobType_JOB_TYPE_PROBE_DESTINATION {
			t.Fatalf("assignments = %v", sent)
		}
		var payload map[string]any
		if err := json.Unmarshal(sent[0].Payload, &payload); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if payload["type"] != "local" || payload["repo_url"] != "/srv/backups" {
			t.Errorf("payload = %v", payload)
		}
		if _, ok := payload["repo_password"]; ok {
			t.Error("the payload carries a repository password")
		}

		stream.probeResult = []byte(`{"backend":"local","reachable":{"status":"failed"}}`)
		resp = e.post(t, probeURL(dest.ID.String()), token, map[string]string{"agent_id": agentID, "role": "maintenance"})
		assertStatus(t, resp, http.StatusOK)

		var detail struct {
			ProbeResults map[string]struct {
				AgentID string `json:"agent_id"`
				Result  struct {
					Reachable struct {
						Status string `json:"status"`
					} `json:"reachable"`
				} `json:"result"`
			} `json:"probe_results"`
		}
		decodeData(t, e.get(t, "/api/v1/destinations/"+dest.ID.String(), token), &detail)
		if len(detail.ProbeResults) != 2 ||
			detail.ProbeResults["backup"].Result.Reachable.Status != "allowed" ||
			detail.ProbeResults["maintenance"].Result.Reachable.Status != "failed" ||
			detail.ProbeResults["backup"].AgentID != agentID {
			t.Errorf("probe_results = %+v", detail.ProbeResults)
		}
	})

	t.Run("an agent that predates the probe gets a clear error", func(t *testing.T) {
		e := newTestEnv(t)
		dest := createDBDestination(t, e.deps, "s3-dest", "s3")
		agentID := connectDBFakeAgent(t, e, &fakeAgentStream{probeErr: "unsupported job type: JOB_TYPE_PROBE_DESTINATION"})
		resp := e.post(t, probeURL(dest.ID.String()), e.adminToken(t), map[string]string{"agent_id": agentID})
		assertStatus(t, resp, http.StatusUnprocessableEntity)

		var detail struct {
			ProbeResults map[string]any `json:"probe_results"`
		}
		decodeData(t, e.get(t, "/api/v1/destinations/"+dest.ID.String(), e.adminToken(t)), &detail)
		if detail.ProbeResults == nil || len(detail.ProbeResults) != 0 {
			t.Errorf("probe_results = %v, want an empty object", detail.ProbeResults)
		}
	})
}
