package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// TestPreviewRetentionScope_MaintenanceCredentialsAndKeepOptions checks that
// the preview runs like the sweep it previews: with the maintenance
// credentials (ADR 0031) and with the keep-within and keep-tag rules, which
// also count as keep rules on their own.
func TestPreviewRetentionScope_MaintenanceCredentialsAndKeepOptions(t *testing.T) {
	newFixture := func(t *testing.T, e *testEnv, optionsCapable bool) scopeFixture {
		t.Helper()
		ctx := context.Background()
		agent := &db.Agent{Name: "maint", Status: "online", RepositoryRetentionAvailable: true, RetentionOptionsAvailable: optionsCapable}
		if err := e.deps.agents.Create(ctx, agent); err != nil {
			t.Fatalf("create agent: %v", err)
		}
		dest := &db.Destination{Name: "offsite", Type: "s3", Config: `{"bucket":"backups","endpoint":"s3.example.com"}`,
			Credentials:            db.EncryptedString(`{"access_key":"BACKUPKEY","secret_key":"backup-secret"}`),
			MaintenanceCredentials: db.EncryptedString(`{"access_key":"MAINTENANCEKEY","secret_key":"maintenance-secret"}`),
			Enabled:                true, RetentionEnabled: true, RetentionSchedule: "0 2 * * *",
			RetentionWithin: "30d", RetentionKeepTags: `["keep"]`,
			RetentionAgentID: &agent.ID, RepoPassword: db.EncryptedString("imported-pass")}
		if err := e.deps.dests.Create(ctx, dest); err != nil {
			t.Fatalf("create destination: %v", err)
		}
		f := scopeFixture{dest: dest, agent: agent, stream: &fakeAgentStream{mgr: e.mgr, agentID: agent.ID.String()}}
		f.stream.preview = &proto.ForgetPreviewReport{}
		e.mgr.Register(f.stream.agentID, "maint-host", false, f.stream)
		return f
	}

	t.Run("payload", func(t *testing.T) {
		e := newTestEnv(t)
		f := newFixture(t, e, true)
		resp := e.post(t, f.url("/preview"), e.adminToken(t), map[string]any{"group_by": "host,paths"})
		assertStatus(t, resp, http.StatusOK)
		_ = resp.Body.Close()

		sent := f.stream.assignments()
		if len(sent) != 1 || sent[0].Type != proto.JobType_JOB_TYPE_FORGET_PREVIEW {
			t.Fatalf("assignments = %v, want one FORGET_PREVIEW", sent)
		}
		var payload forgetPreviewPayload
		if err := json.Unmarshal(sent[0].Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.Env["AWS_ACCESS_KEY_ID"] != "MAINTENANCEKEY" || payload.Env["AWS_SECRET_ACCESS_KEY"] != "maintenance-secret" {
			t.Errorf("env key = %q, want the maintenance credentials", payload.Env["AWS_ACCESS_KEY_ID"])
		}
		if payload.Retention.Within != "30d" || len(payload.Retention.KeepTags) != 1 || payload.Retention.KeepTags[0] != "keep" {
			t.Errorf("keep rules = %+v, want keep-within 30d and keep-tag keep", payload.Retention)
		}
	})

	t.Run("an agent without the retention options capability", func(t *testing.T) {
		e := newTestEnv(t)
		f := newFixture(t, e, false)
		resp := e.post(t, f.url("/preview"), e.adminToken(t), map[string]any{"group_by": "host,paths"})
		assertStatus(t, resp, http.StatusConflict)
		_ = resp.Body.Close()
		if sent := f.stream.assignments(); len(sent) != 0 {
			t.Errorf("assignments = %v, want none", sent)
		}
	})
}

// TestAPITokens_MaintenanceCredentialsKeepOnTokenUpdate checks that setting or
// removing a destination's maintenance credentials (ADR 0031) needs a
// session, like its credentials (ADR 0030).
func TestAPITokens_MaintenanceCredentialsKeepOnTokenUpdate(t *testing.T) {
	e := newTestEnv(t)
	adminID := createDBUser(t, e.deps, "admin@test.local", "admin")
	write := createAPIToken(t, e, adminID, "admin", map[string]any{"name": "ansible", "scope": "write"})
	session := e.tokenForUser(t, adminID, "admin")
	const maintenance = `{"access_key":"m","secret_key":"ms"}`
	s3 := map[string]any{
		"name": "offsite", "type": "s3",
		"config":                  `{"bucket":"backups","endpoint":"s3.example.com"}`,
		"maintenance_credentials": maintenance,
	}

	// Create: maintenance credentials need a session.
	assertErrorCode(t, e.post(t, "/api/v1/destinations", write.Token, s3), http.StatusForbidden, "api_token_forbidden")
	s3["credentials"] = `{"access_key":"a","secret_key":"s"}`
	resp := e.post(t, "/api/v1/destinations", session, s3)
	assertStatus(t, resp, http.StatusCreated)
	var created struct {
		ID string `json:"id"`
	}
	decodeData(t, resp, &created)
	path := "/api/v1/destinations/" + created.ID

	// Update: setting or removing them needs a session; blank ones change
	// nothing, so a token may send them.
	assertErrorCode(t, e.patch(t, path, write.Token, map[string]any{"maintenance_credentials": `{"access_key":"n","secret_key":"ns"}`}),
		http.StatusForbidden, "api_token_forbidden")
	assertErrorCode(t, e.patch(t, path, write.Token, map[string]any{"remove_maintenance_credentials": true}),
		http.StatusForbidden, "api_token_forbidden")
	resp = e.patch(t, path, write.Token, map[string]any{"name": "offsite-2", "maintenance_credentials": `{"access_key":"","secret_key":""}`})
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
	stored, err := e.deps.dests.GetByID(context.Background(), uuid.MustParse(created.ID))
	if err != nil {
		t.Fatal(err)
	}
	if stored.Name != "offsite-2" || string(stored.MaintenanceCredentials) != maintenance {
		t.Errorf("after token updates: name %q, maintenance credentials kept: %v", stored.Name, string(stored.MaintenanceCredentials) == maintenance)
	}
	resp = e.patch(t, path, session, map[string]any{"remove_maintenance_credentials": true})
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
}

// TestDestinationProbe_RoleCredentialsAndS3Options checks that a probe tests
// the credentials of the role it names (ADR 0031) and carries the S3
// provider options a job gets.
func TestDestinationProbe_RoleCredentialsAndS3Options(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	dest := &db.Destination{Name: "minio", Type: "s3", Enabled: true,
		Config:                 `{"bucket":"b","endpoint":"https://minio.lan:9000","bucket_lookup":"dns","list_objects_v1":"true","ca_cert":"-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"}`,
		Credentials:            db.EncryptedString(`{"access_key":"BACKUPKEY","secret_key":"backup-secret"}`),
		MaintenanceCredentials: db.EncryptedString(`{"access_key":"MAINTENANCEKEY","secret_key":"maintenance-secret"}`)}
	if err := e.deps.dests.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	stream := &fakeAgentStream{probeResult: []byte(`{"backend":"s3","reachable":{"status":"allowed"}}`)}
	agentID := connectDBFakeAgent(t, e, stream)
	token := e.adminToken(t)

	for i, tc := range []struct{ role, wantKey string }{
		{"backup", "BACKUPKEY"},
		{"maintenance", "MAINTENANCEKEY"},
	} {
		resp := e.post(t, "/api/v1/destinations/"+dest.ID.String()+"/probe", token, map[string]string{"agent_id": agentID, "role": tc.role})
		assertStatus(t, resp, http.StatusOK)
		_ = resp.Body.Close()
		sent := stream.assignments()
		if len(sent) != i+1 {
			t.Fatalf("assignments = %d, want %d", len(sent), i+1)
		}
		var payload probePayload
		if err := json.Unmarshal(sent[i].Payload, &payload); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if payload.Env["AWS_ACCESS_KEY_ID"] != tc.wantKey {
			t.Errorf("%s probe: key %q, want %q", tc.role, payload.Env["AWS_ACCESS_KEY_ID"], tc.wantKey)
		}
		for _, name := range []string{"ARKEEP_S3_BUCKET_LOOKUP", "ARKEEP_S3_LIST_OBJECTS_V1", "ARKEEP_S3_CA_CERT"} {
			if payload.Env[name] == "" {
				t.Errorf("%s probe: %s missing from the env", tc.role, name)
			}
		}
	}
}

// TestDestinationProbe_StaleFollowsTheRoleCredentials: with maintenance
// credentials (ADR 0031) each role's probe fingerprints the credentials that
// role uses, so a change of the maintenance key marks only the maintenance
// probe stale, and a change of the backup key only the backup probe.
func TestDestinationProbe_StaleFollowsTheRoleCredentials(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	dest := &db.Destination{Name: "minio", Type: "s3", Enabled: true,
		Config:                 `{"bucket":"backups","endpoint":"https://minio.example.com:9000"}`,
		Credentials:            db.EncryptedString(`{"access_key":"BACKUPKEY","secret_key":"backup-secret"}`),
		MaintenanceCredentials: db.EncryptedString(`{"access_key":"MAINTENANCEKEY","secret_key":"maintenance-secret"}`)}
	if err := e.deps.dests.Create(ctx, dest); err != nil {
		t.Fatalf("create destination: %v", err)
	}
	stream := &fakeAgentStream{probeResult: []byte(`{"backend":"s3","reachable":{"status":"allowed"}}`)}
	agentID := connectDBFakeAgent(t, e, stream)
	token := e.adminToken(t)
	for _, role := range []string{"backup", "maintenance"} {
		resp := e.post(t, "/api/v1/destinations/"+dest.ID.String()+"/probe", token, map[string]string{"agent_id": agentID, "role": role})
		assertStatus(t, resp, http.StatusOK)
		_ = resp.Body.Close()
	}

	stale := func() map[string]bool {
		t.Helper()
		var detail struct {
			HasMaintenanceCredentials bool `json:"has_maintenance_credentials"`
			ProbeResults              map[string]struct {
				Stale bool `json:"stale"`
			} `json:"probe_results"`
		}
		decodeData(t, e.get(t, "/api/v1/destinations/"+dest.ID.String(), token), &detail)
		if !detail.HasMaintenanceCredentials {
			t.Fatal("has_maintenance_credentials = false")
		}
		return map[string]bool{"backup": detail.ProbeResults["backup"].Stale, "maintenance": detail.ProbeResults["maintenance"].Stale}
	}
	edit := func(mutate func(*db.Destination)) {
		t.Helper()
		d, err := e.deps.dests.GetByID(ctx, dest.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		mutate(d)
		if err := e.deps.dests.Update(ctx, d); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}

	if got := stale(); got["backup"] || got["maintenance"] {
		t.Fatalf("fresh probes stale: %v", got)
	}
	edit(func(d *db.Destination) {
		d.MaintenanceCredentials = db.EncryptedString(`{"access_key":"NEWMAINTENANCEKEY","secret_key":"new-secret"}`)
	})
	if got := stale(); got["backup"] || !got["maintenance"] {
		t.Fatalf("after a maintenance key change: %v, want only maintenance stale", got)
	}
	resp := e.post(t, "/api/v1/destinations/"+dest.ID.String()+"/probe", token, map[string]string{"agent_id": agentID, "role": "maintenance"})
	assertStatus(t, resp, http.StatusOK)
	_ = resp.Body.Close()
	edit(func(d *db.Destination) {
		d.Credentials = db.EncryptedString(`{"access_key":"NEWBACKUPKEY","secret_key":"new-secret"}`)
	})
	if got := stale(); !got["backup"] || got["maintenance"] {
		t.Fatalf("after a backup key change: %v, want only backup stale", got)
	}
}
