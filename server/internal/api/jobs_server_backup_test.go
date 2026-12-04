package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// TestJobs_ServerBackupOnlyForAdminSessions: a server self-backup job is
// listed, read, its logs read and cancelled only by an admin's session. A
// user session and an API token, an admin's included, see no such job.
func TestJobs_ServerBackupOnlyForAdminSessions(t *testing.T) {
	e := newTestEnv(t)
	agent := createDBAgent(t, e.deps, "maintenance")
	sb := &db.Job{AgentID: agent.ID, Type: selfbackup.JobType, Status: "running"}
	if err := e.deps.jobs.Create(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	other := createDBJob(t, e.deps)

	adminID := createDBUser(t, e.deps, "admin@test.local", "admin")
	tokens := map[string]string{
		"user session":    e.userToken(t),
		"admin API token": createAPIToken(t, e, adminID, "admin", map[string]any{"name": "ro"}).Token,
	}
	for name, tok := range tokens {
		t.Run(name, func(t *testing.T) {
			resp := e.get(t, "/api/v1/jobs", tok)
			assertStatus(t, resp, http.StatusOK)
			var list struct {
				Items []struct {
					ID string `json:"id"`
				} `json:"items"`
				Total int64 `json:"total"`
			}
			decodeData(t, resp, &list)
			if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != other.ID.String() {
				t.Errorf("list = %+v, want only the backup job", list)
			}
			for _, path := range []string{"/api/v1/jobs/" + sb.ID.String(), "/api/v1/jobs/" + sb.ID.String() + "/logs"} {
				resp := e.get(t, path, tok)
				_ = resp.Body.Close()
				assertStatus(t, resp, http.StatusNotFound)
			}
			// The other job stays readable.
			resp = e.get(t, "/api/v1/jobs/"+other.ID.String()+"/logs", tok)
			_ = resp.Body.Close()
			assertStatus(t, resp, http.StatusOK)
		})
	}

	// An admin session lists, reads and cancels it.
	resp := e.get(t, "/api/v1/jobs/"+sb.ID.String(), e.adminToken(t))
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
	resp = e.get(t, "/api/v1/jobs", e.adminToken(t))
	var list struct {
		Total int64 `json:"total"`
	}
	decodeData(t, resp, &list)
	if list.Total != 2 {
		t.Errorf("admin session lists %d jobs, want 2", list.Total)
	}
	resp = e.post(t, "/api/v1/jobs/"+sb.ID.String()+"/cancel", e.adminToken(t), nil)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
}

// TestSeesServerBackupJobs: only an admin's session, never a token of any
// role, sees (and so can cancel) a server backup job.
func TestSeesServerBackupJobs(t *testing.T) {
	req := func(role string, token *db.APIToken) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		ctx := context.WithValue(r.Context(), contextKeyUser, &auth.Claims{UserID: "u", Role: role})
		if token != nil {
			ctx = context.WithValue(ctx, contextKeyAPIToken, token)
		}
		return r.WithContext(ctx)
	}
	for _, tc := range []struct {
		name  string
		r     *http.Request
		wants bool
	}{
		{"admin session", req("admin", nil), true},
		{"user session", req("user", nil), false},
		{"admin API token", req("admin", &db.APIToken{}), false},
		{"no claims", httptest.NewRequest(http.MethodGet, "/", nil), false},
	} {
		if got := seesServerBackupJobs(tc.r); got != tc.wants {
			t.Errorf("%s: sees = %v, want %v", tc.name, got, tc.wants)
		}
	}
}
