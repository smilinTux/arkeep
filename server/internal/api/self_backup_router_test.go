package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/go-chi/chi/v5"
)

// adminTokenAuthenticator accepts any API token and hands it the admin role
// and the widest scope, the way a write-scoped admin token could on a
// release where tokens carry their owner's role. The self-backup and recovery
// kit routes must refuse it all the same.
type adminTokenAuthenticator struct{}

func (adminTokenAuthenticator) ValidateAPIToken(context.Context, string) (*auth.Claims, *db.APIToken, error) {
	return &auth.Claims{UserID: "00000000-0000-0000-0000-000000000001", Email: "token@test.local", Role: "admin"},
		&db.APIToken{Scope: "admin"}, nil
}

func isSessionOnlyRoute(route string) bool {
	return strings.HasPrefix(route, "/api/v1/settings/self-backup") ||
		strings.HasPrefix(route, "/api/v1/settings/recovery-kit")
}

// TestSelfBackupRoutes_NeverReachableWithAPIToken walks the real router: every
// self-backup and recovery kit route, present and future, must carry
// RequireInteractiveSession, and a request with an admin-claims token must be
// refused on each of them whatever its method.
func TestSelfBackupRoutes_NeverReachableWithAPIToken(t *testing.T) {
	var router *chi.Mux
	newTestEnvWithConfig(t, func(c *RouterConfig) {
		c.APITokenValidator = adminTokenAuthenticator{}
		router = NewRouter(*c)
	})

	guard := reflect.ValueOf(RequireInteractiveSession).Pointer()
	type route struct{ method, path string }
	var found []route
	err := chi.Walk(router, func(method, path string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if !isSessionOnlyRoute(path) {
			return nil
		}
		found = append(found, route{method, path})
		for _, mw := range mws {
			if reflect.ValueOf(mw).Pointer() == guard {
				return nil
			}
		}
		t.Errorf("%s %s is not behind RequireInteractiveSession", method, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The walk must see the routes it guards, or it proves nothing.
	want := map[string]bool{
		"GET /api/v1/settings/self-backup":             false,
		"PUT /api/v1/settings/self-backup":             false,
		"POST /api/v1/settings/self-backup/run":        false,
		"POST /api/v1/settings/self-backup/rotate-key": false,
		"GET /api/v1/settings/recovery-kit":            false,
		"POST /api/v1/settings/recovery-kit":           false,
	}
	for _, r := range found {
		want[r.method+" "+r.path] = true
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("route %s not found in the router", k)
		}
	}

	srv := httptest.NewServer(router)
	defer srv.Close()
	for _, r := range found {
		req, err := http.NewRequest(r.method, srv.URL+r.path, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+auth.APITokenPrefix+"test-token-not-real")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s with an admin API token: status %d, want 403", r.method, r.path, resp.StatusCode)
		}
		// A GET passes the read-only check of today's tokens: what stops it
		// must be the session-only guard, not the role.
		if r.method == http.MethodGet && !strings.Contains(string(body), "api_token_forbidden") {
			t.Errorf("GET %s with an admin API token was not refused as a token: %s", r.path, body)
		}
	}
}
