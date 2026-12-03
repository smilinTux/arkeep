package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func diffURL(id uuid.UUID, base, agentID string) string {
	u := "/api/v1/snapshots/" + id.String() + "/diff?agent_id=" + agentID
	if base != "" {
		u += "&base=" + base
	}
	return u
}

func TestSnapshotHandler_Diff(t *testing.T) {
	t.Run("compares with the previous snapshot of the series by default", func(t *testing.T) {
		e := newTestEnv(t)
		s, dest := createDBImportedSnapshot(t, e.deps, "repo-secret")
		prev := addSeriesSnapshot(t, e.deps, dest, "", s.SnapshotAt.Add(-24*time.Hour))
		addSeriesSnapshot(t, e.deps, dest, "", s.SnapshotAt.Add(-48*time.Hour))
		addSeriesSnapshot(t, e.deps, dest, "other-host", s.SnapshotAt.Add(-time.Hour))

		var got snapshotQueryPayload
		stream := &fakeAgentStream{query: func(payload []byte) ([]byte, string) {
			_ = json.Unmarshal(payload, &got)
			return []byte(`{"changes":[{"path":"/data/a","kind":"added","type":"file","size_after":5}],"truncated":false,"counts":{"added":1},"added":{"files":1,"dirs":0,"bytes":5},"removed":{"files":0,"dirs":0,"bytes":0}}`), ""
		}}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.get(t, diffURL(s.ID, "", agentID), e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data struct {
			Base   snapshotRef `json:"base"`
			Target snapshotRef `json:"target"`
			Diff   struct {
				Counts map[string]int `json:"counts"`
			} `json:"diff"`
		}
		decodeData(t, resp, &data)

		if got.Op != "diff" || got.Diff == nil || got.Diff.Base != prev.SnapshotID || got.Diff.Target != s.SnapshotID || got.Diff.RepoPassword != "repo-secret" {
			t.Fatalf("query = %+v, want a diff from the previous snapshot", got.Diff)
		}
		if data.Base.ID != prev.ID.String() || data.Target.ID != s.ID.String() || data.Diff.Counts["added"] != 1 {
			t.Errorf("response = %+v", data)
		}
	})

	t.Run("compares with a chosen snapshot of the same destination", func(t *testing.T) {
		e := newTestEnv(t)
		s, dest := createDBImportedSnapshot(t, e.deps, "repo-secret")
		other := addSeriesSnapshot(t, e.deps, dest, "other-host", s.SnapshotAt.Add(time.Hour))
		var got snapshotQueryPayload
		stream := &fakeAgentStream{query: func(payload []byte) ([]byte, string) {
			_ = json.Unmarshal(payload, &got)
			return []byte(`{"changes":[],"counts":{}}`), ""
		}}
		agentID := connectDBFakeAgent(t, e, stream)

		resp := e.get(t, diffURL(s.ID, other.ID.String(), agentID), e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		if got.Diff == nil || got.Diff.Base != other.SnapshotID {
			t.Errorf("query = %+v, want the chosen base", got.Diff)
		}
	})

	t.Run("refuses bases it cannot compare with", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		elsewhere, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		agentID := connectDBFakeAgent(t, e, &fakeAgentStream{})

		for name, tc := range map[string]struct {
			base   string
			status int
			want   string
		}{
			"first of its series": {"", http.StatusUnprocessableEntity, "no earlier snapshot"},
			"other destination":   {elsewhere.ID.String(), http.StatusBadRequest, "same destination"},
			"itself":              {s.ID.String(), http.StatusBadRequest, "two different snapshots"},
			"unknown":             {uuid.NewString(), http.StatusBadRequest, "does not exist"},
			"not a uuid":          {"abc", http.StatusBadRequest, "valid UUID"},
		} {
			t.Run(name, func(t *testing.T) {
				resp := e.get(t, diffURL(s.ID, tc.base, agentID), e.adminToken(t))
				assertStatus(t, resp, tc.status)
				raw, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(raw), tc.want) {
					t.Errorf("body = %s, want %q", raw, tc.want)
				}
			})
		}
	})

	t.Run("is admin only", func(t *testing.T) {
		e := newTestEnv(t)
		s, _ := createDBImportedSnapshot(t, e.deps, "repo-secret")
		resp := e.get(t, diffURL(s.ID, "", "x"), e.userToken(t))
		assertStatus(t, resp, http.StatusForbidden)
	})
}
