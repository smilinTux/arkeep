package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/db"
	proto "github.com/arkeep-io/arkeep/shared/proto"
)

func TestValidateRestoreOptions(t *testing.T) {
	tests := []struct {
		name     string
		opts     restoreOptions
		target   string
		includes []string
		wantErr  string
	}{
		{"defaults", restoreOptions{}, "/", nil, ""},
		{"every mode", restoreOptions{Overwrite: "if-newer", Verify: true}, "/restore", nil, ""},
		{"unknown mode", restoreOptions{Overwrite: "sometimes"}, "/restore", nil, "overwrite must be one of"},
		{"exact match to a folder", restoreOptions{Delete: true}, "/restore", nil, ""},
		{"exact match in place of a selection", restoreOptions{Delete: true}, "/", []string{"/srv/app"}, ""},
		{"exact match in place of everything", restoreOptions{Delete: true}, "/", nil, "select them first"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validateRestoreOptions(tt.opts, tt.target, tt.includes)
			if tt.wantErr == "" && got != "" || tt.wantErr != "" && !strings.Contains(got, tt.wantErr) {
				t.Errorf("validateRestoreOptions() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestSnapshotHandler_RestoreOptions(t *testing.T) {
	t.Run("sends the options to the agent and records them on the job", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		stream := &fakeAgentStream{}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+"/restore", e.adminToken(t), map[string]any{
			"agent_id":      agentID,
			"target_path":   "/",
			"include_paths": []string{"/data/docs"},
			"overwrite":     "if-changed",
			"delete":        true,
			"verify":        true,
		})
		assertStatus(t, resp, http.StatusOK)

		sent := stream.assignments()
		if len(sent) != 1 || sent[0].Type != proto.JobType_JOB_TYPE_RESTORE {
			t.Fatalf("assignments = %v, want one restore", sent)
		}
		var payload restorePayload
		if err := json.Unmarshal(sent[0].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		want := restoreOptions{Overwrite: "if-changed", Delete: true, Verify: true}
		if payload.restoreOptions != want {
			t.Errorf("payload options = %+v, want %+v", payload.restoreOptions, want)
		}

		var job db.Job
		if err := e.deps.gdb.Where("agent_id = ?", agentID).First(&job).Error; err != nil {
			t.Fatalf("load job: %v", err)
		}
		var params restoreJobParams
		if err := json.Unmarshal([]byte(job.Params), &params); err != nil {
			t.Fatalf("job params %q: %v", job.Params, err)
		}
		if params.TargetPath != "/" || params.Paths != 1 || params.restoreOptions != want {
			t.Errorf("job params = %+v", params)
		}
		if strings.Contains(job.Params, "repo-secret") {
			t.Error("job params hold the repository password")
		}
	})

	for _, tc := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"refuses an unknown overwrite mode", map[string]any{"target_path": "/restore", "overwrite": "sometimes"}, "overwrite must be one of"},
		{"refuses an exact match of everything in place", map[string]any{"target_path": "/", "delete": true}, "select them first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
			stream := &fakeAgentStream{}
			tc.body["agent_id"] = connectDBFakeAgent(t, e, stream)

			for _, path := range []string{"/restore", "/restore/preview"} {
				resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+path, e.adminToken(t), tc.body)
				assertStatus(t, resp, http.StatusBadRequest)
				raw, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(raw), tc.want) {
					t.Errorf("%s: body = %s, want %q", path, raw, tc.want)
				}
			}
			if n := len(stream.assignments()); n != 0 {
				t.Errorf("sent %d assignments, want none", n)
			}
		})
	}
}

func TestSnapshotHandler_PreviewRestore(t *testing.T) {
	t.Run("returns the agent's dry run and creates no job", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		var got snapshotQueryPayload
		stream := &fakeAgentStream{query: func(payload []byte) ([]byte, string) {
			_ = json.Unmarshal(payload, &got)
			return []byte(`{"files":{"updated":2},"bytes":{"updated":300},"items":[],"truncated":false,"summary":{"total_files":2}}`), ""
		}}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+"/restore/preview", e.adminToken(t), map[string]any{
			"agent_id":    agentID,
			"target_path": "/restore",
			"overwrite":   "if-newer",
		})
		assertStatus(t, resp, http.StatusOK)
		var data struct {
			Files map[string]int `json:"files"`
		}
		decodeData(t, resp, &data)
		if data.Files["updated"] != 2 {
			t.Errorf("files = %v, want the agent's counts", data.Files)
		}

		if got.Op != "restore_preview" || got.RestorePreview == nil {
			t.Fatalf("query payload = %+v, want a restore preview", got)
		}
		if p := got.RestorePreview; p.TargetPath != "/restore" || p.Overwrite != "if-newer" || p.RepoPassword != "repo-secret" || p.ResticSnapshotID != s.SnapshotID {
			t.Errorf("preview payload = %+v", p)
		}

		var count int64
		if err := e.deps.gdb.Model(&db.Job{}).Where("agent_id = ?", agentID).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("stored %d jobs, want 0", count)
		}
	})

	t.Run("passes the agent's error on as 502", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		stream := &fakeAgentStream{query: func([]byte) ([]byte, string) { return nil, "restic: wrong password" }}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+"/restore/preview", e.adminToken(t), map[string]any{
			"agent_id": agentID, "target_path": "/restore",
		})
		assertStatus(t, resp, http.StatusBadGateway)
		raw, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(raw), "wrong password") {
			t.Errorf("body = %s, want the agent's error", raw)
		}
	})

	t.Run("returns 503 for an offline agent", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		agent := createDBAgent(t, e.deps, "offline-agent")
		resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+"/restore/preview", e.adminToken(t), map[string]any{
			"agent_id": agent.ID.String(), "target_path": "/restore",
		})
		assertStatus(t, resp, http.StatusServiceUnavailable)
	})

	t.Run("is admin only", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		resp := e.post(t, "/api/v1/snapshots/"+s.ID.String()+"/restore/preview", e.userToken(t), map[string]any{
			"agent_id": "x", "target_path": "/restore",
		})
		assertStatus(t, resp, http.StatusForbidden)
	})
}
