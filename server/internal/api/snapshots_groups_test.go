package api

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// groupFixture holds two policies on one destination: web with snapshots of
// two hosts, db with one host, and one imported snapshot of no policy.
type groupFixture struct {
	web, dbp *db.Policy
	dest     *db.Destination
	now      time.Time
}

func newGroupFixture(t *testing.T, deps *testDeps) groupFixture {
	t.Helper()
	ctx := context.Background()
	agent := createDBAgent(t, deps, "agent-"+uuid.NewString())
	f := groupFixture{
		web:  createDBPolicy(t, deps, "web-"+uuid.NewString(), agent.ID),
		dbp:  createDBPolicy(t, deps, "db-"+uuid.NewString(), agent.ID),
		dest: createDBDestination(t, deps, "dest-"+uuid.NewString(), "local"),
		now:  time.Now().UTC().Truncate(time.Second),
	}
	add := func(policy *db.Policy, host string, ago time.Duration, size int64) {
		s := &db.Snapshot{DestinationID: f.dest.ID, SnapshotID: uuid.NewString(), Hostname: host,
			SnapshotAt: f.now.Add(-ago), SizeBytes: size}
		if policy != nil {
			s.PolicyID = &policy.ID
		} else {
			s.IsImported = true
		}
		if err := deps.snaps.Create(ctx, s); err != nil {
			t.Fatalf("create snapshot: %v", err)
		}
	}
	day := 24 * time.Hour
	add(f.web, "web-01", time.Hour, 100)
	add(f.web, "web-01", day+time.Hour, 50)
	add(f.web, "web-01", 40*day, 10) // outside a 30 day timeline
	add(f.web, "web-02", 2*time.Hour, 7)
	add(f.dbp, "db-01", 3*day+time.Hour, 1000)
	add(nil, "old-nas", 60*day, 5)
	return f
}

func TestSnapshotHandler_Groups(t *testing.T) {
	e := newTestEnv(t)
	f := newGroupFixture(t, e.deps)

	get := func(t *testing.T, query url.Values) listSnapshotGroupsResponse {
		t.Helper()
		resp := e.get(t, "/api/v1/snapshots/groups?"+query.Encode(), e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)
		var data listSnapshotGroupsResponse
		decodeData(t, resp, &data)
		return data
	}

	t.Run("groups by policy and host, newest group first", func(t *testing.T) {
		from := f.now.Add(-30 * 24 * time.Hour)
		got := get(t, url.Values{"timeline_from": {from.Format(time.RFC3339)}})
		if len(got.Items) != 4 {
			t.Fatalf("groups = %d, want 4: %+v", len(got.Items), got.Items)
		}
		web01 := got.Items[0]
		if web01.Hostname != "web-01" || web01.PolicyName != f.web.Name || web01.Count != 3 || web01.SizeBytes != 160 {
			t.Errorf("first group = %+v, want web-01 of %s with 3 snapshots and 160 bytes", web01, f.web.Name)
		}
		if web01.LastAt != f.now.Add(-time.Hour).Format(time.RFC3339) {
			t.Errorf("last_at = %s", web01.LastAt)
		}
		if len(web01.Timeline) != 30 || web01.Timeline[29] != 1 || web01.Timeline[28] != 1 {
			t.Errorf("timeline = %v, want one snapshot on each of the last two days", web01.Timeline)
		}
		if got.Items[1].Hostname != "web-02" || got.Items[2].Hostname != "db-01" {
			t.Errorf("order = %s, %s, want web-02 then db-01", got.Items[1].Hostname, got.Items[2].Hostname)
		}
		imported := got.Items[3]
		if imported.PolicyID != nil || imported.Hostname != "old-nas" || imported.Count != 1 {
			t.Errorf("imported group = %+v, want no policy on old-nas", imported)
		}
	})

	t.Run("applies the policy filter", func(t *testing.T) {
		got := get(t, url.Values{"policy_id": {f.dbp.ID.String()}})
		if len(got.Items) != 1 || got.Items[0].Hostname != "db-01" || got.TimelineDays != 30 {
			t.Errorf("groups = %+v", got)
		}
	})

	t.Run("takes the timeline length", func(t *testing.T) {
		got := get(t, url.Values{"timeline_days": {"7"}})
		if got.TimelineDays != 7 || len(got.Items[0].Timeline) != 7 {
			t.Errorf("timeline_days = %d, timeline = %v", got.TimelineDays, got.Items[0].Timeline)
		}
	})

	for _, bad := range []string{"timeline_days=0", "timeline_days=91", "timeline_from=yesterday", "policy_id=nope"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			resp := e.get(t, "/api/v1/snapshots/groups?"+bad, e.adminToken(t))
			assertStatus(t, resp, http.StatusBadRequest)
		})
	}
}

func TestSnapshotHandler_List_GroupFilters(t *testing.T) {
	e := newTestEnv(t)
	f := newGroupFixture(t, e.deps)

	tests := []struct {
		query url.Values
		want  int64
	}{
		{url.Values{"policy_id": {f.web.ID.String()}, "hostname": {"web-01"}}, 3},
		{url.Values{"policy_id": {f.web.ID.String()}, "destination_id": {f.dest.ID.String()}}, 4},
		{url.Values{"policy_id": {"none"}}, 1},
		{url.Values{"hostname": {"db-01"}}, 1},
		{url.Values{"hostname": {""}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.query.Encode(), func(t *testing.T) {
			resp := e.get(t, "/api/v1/snapshots?"+tt.query.Encode(), e.adminToken(t))
			assertStatus(t, resp, http.StatusOK)
			var data struct {
				Items []snapshotResponse `json:"items"`
				Total int64              `json:"total"`
			}
			decodeData(t, resp, &data)
			if data.Total != tt.want || int64(len(data.Items)) != tt.want {
				t.Errorf("total = %d, items = %d, want %d", data.Total, len(data.Items), tt.want)
			}
		})
	}
}
