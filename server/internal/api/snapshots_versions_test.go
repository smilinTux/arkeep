package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// addSeriesSnapshot records another imported snapshot on dest, from the same
// host as the one createDBImportedSnapshot makes, taken at.
func addSeriesSnapshot(t *testing.T, deps *testDeps, dest *db.Destination, hostname string, at time.Time) *db.Snapshot {
	t.Helper()
	s := &db.Snapshot{
		DestinationID: dest.ID,
		IsImported:    true,
		SnapshotID:    uuid.NewString(),
		Hostname:      hostname,
		Sources:       `["/data"]`,
		Tags:          `[]`,
		SnapshotAt:    at,
	}
	if err := deps.snaps.Create(context.Background(), s); err != nil {
		t.Fatalf("addSeriesSnapshot: %v", err)
	}
	return s
}

func versionsURL(id uuid.UUID, path, agentID string) string {
	q := url.Values{"path": {path}}
	if agentID != "" {
		q.Set("agent_id", agentID)
	}
	return "/api/v1/snapshots/" + id.String() + "/versions?" + q.Encode()
}

func TestSnapshotHandler_FileVersions(t *testing.T) {
	t.Run("lists the path in every snapshot of the series, newest first", func(t *testing.T) {
		e := newTestEnv(t)
		s, dest := createDBImportedSnapshot(t, e.deps, "repo-secret")
		older := addSeriesSnapshot(t, e.deps, dest, "", s.SnapshotAt.Add(-48*time.Hour))
		gone := addSeriesSnapshot(t, e.deps, dest, "", s.SnapshotAt.Add(-24*time.Hour))
		addSeriesSnapshot(t, e.deps, dest, "other-host", s.SnapshotAt.Add(-time.Hour))

		var got snapshotQueryPayload
		stream := &fakeAgentStream{query: func(payload []byte) ([]byte, string) {
			_ = json.Unmarshal(payload, &got)
			answer := `{"versions":[{"snapshot":"` + s.SnapshotID + `","type":"file","size":140,"mtime":"2026-12-03T04:19:01Z"}],"missing":["` + gone.SnapshotID + `"]}`
			return []byte(answer), ""
		}}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.get(t, versionsURL(s.ID, "/data/report.xlsx", agentID), e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data fileVersionsResponse
		decodeData(t, resp, &data)

		if got.Op != "file_versions" || got.FileVersions == nil {
			t.Fatalf("query payload = %+v, want file versions", got)
		}
		p := got.FileVersions
		if p.Path != "/data/report.xlsx" || p.RepoPassword != "repo-secret" ||
			strings.Join(p.ResticSnapshotIDs, ",") != s.SnapshotID+","+gone.SnapshotID+","+older.SnapshotID {
			t.Errorf("file versions payload = %+v, want the series newest first", p)
		}

		if data.Path != "/data/report.xlsx" || data.Total != 2 || len(data.Items) != 2 {
			t.Fatalf("response = %+v, want 2 snapshots: the missing one is left out", data)
		}
		if v := data.Items[0]; v.SnapshotID != s.ID.String() || !v.Present || v.Size != 140 || v.Type != "file" || v.Mtime == "" {
			t.Errorf("newest = %+v, want the file found by the agent", v)
		}
		if v := data.Items[1]; v.SnapshotID != older.ID.String() || v.Present || v.Size != 0 {
			t.Errorf("oldest = %+v, want an absent version", v)
		}
	})

	t.Run("refuses a path that is not absolute", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		for _, p := range []string{"", "/", "data/x"} {
			resp := e.get(t, versionsURL(s.ID, p, ""), e.adminToken(t))
			assertStatus(t, resp, http.StatusBadRequest)
		}
	})

	t.Run("passes the agent's error on as 502", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		stream := &fakeAgentStream{query: func([]byte) ([]byte, string) {
			return nil, `this agent does not support the snapshot query "file_versions": update the agent`
		}}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.get(t, versionsURL(s.ID, "/data/x", agentID), e.adminToken(t))
		assertStatus(t, resp, http.StatusBadGateway)
		raw, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(raw), "update the agent") {
			t.Errorf("body = %s, want the agent's error", raw)
		}
	})

	t.Run("is admin only", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		resp := e.get(t, versionsURL(s.ID, "/data/x", ""), e.userToken(t))
		assertStatus(t, resp, http.StatusForbidden)
	})
}
