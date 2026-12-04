package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// TestResolveTopics_NotificationsOfOthers: a client always gets its own
// notification topic, and never another user's, even when it asks for it.
func TestResolveTopics_NotificationsOfOthers(t *testing.T) {
	const self = "00000000-0000-0000-0000-00000000000a"
	const other = "00000000-0000-0000-0000-00000000000b"

	topics := url.QueryEscape("job:1,notifications:" + other + ", notifications:" + self + ",agent:2")
	r := httptest.NewRequest("GET", "/api/v1/ws?topics="+topics, nil)
	got := (&WSHandler{}).resolveTopics(r, &auth.Claims{UserID: self})

	want := []string{"notifications:" + self, "job:1", "agent:2"}
	if !slices.Equal(got, want) {
		t.Errorf("topics = %v, want %v", got, want)
	}
}

// TestResolveTopics_ServerBackupJobForAdminsOnly: a non-admin cannot
// subscribe to the job:<id> topic of a server self-backup job, which carries
// its status and log lines; an admin can, and other jobs stay open.
func TestResolveTopics_ServerBackupJobForAdminsOnly(t *testing.T) {
	e := newTestEnv(t)
	agent := createDBAgent(t, e.deps, "maintenance")
	sb := &db.Job{AgentID: agent.ID, Type: selfbackup.JobType, Status: "running"}
	if err := e.deps.jobs.Create(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	other := createDBJob(t, e.deps)
	unknown := uuid.NewString()
	h := &WSHandler{jobs: e.deps.jobs, logger: zap.NewNop()}
	q := url.QueryEscape("job:" + sb.ID.String() + ",job:" + other.ID.String() + ",job:" + unknown)
	r := httptest.NewRequest("GET", "/api/v1/ws?topics="+q, nil)

	got := h.resolveTopics(r, &auth.Claims{UserID: "u", Role: "user"})
	want := []string{"notifications:u", "job:" + other.ID.String(), "job:" + unknown}
	if !slices.Equal(got, want) {
		t.Errorf("user topics = %v, want %v", got, want)
	}
	got = h.resolveTopics(r, &auth.Claims{UserID: "a", Role: "admin"})
	if !slices.Contains(got, "job:"+sb.ID.String()) {
		t.Errorf("admin topics = %v, want the server backup job", got)
	}
}

// TestServeWS_RefusesAPITokens: a WebSocket connection authenticates with a
// session's access token only, so no API token reaches a job topic.
func TestServeWS_RefusesAPITokens(t *testing.T) {
	e := newTestEnv(t)
	adminID := createDBUser(t, e.deps, "ws-admin@test.local", "admin")
	token := createAPIToken(t, e, adminID, "admin", map[string]any{"name": "ws"}).Token
	resp := e.get(t, "/api/v1/ws?token="+url.QueryEscape(token), "")
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusUnauthorized)
}
