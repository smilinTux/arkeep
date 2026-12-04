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
// RequireSession, and a request with an admin-claims token must be
// refused on each of them whatever its method.
func TestSelfBackupRoutes_NeverReachableWithAPIToken(t *testing.T) {
	var router *chi.Mux
	newTestEnvWithConfig(t, func(c *RouterConfig) {
		c.APITokenValidator = adminTokenAuthenticator{}
		router = NewRouter(*c)
	})

	guard := reflect.ValueOf(RequireSession).Pointer()
	type route struct {
		method, path string
		// fromGuard is the route's middleware chain from RequireSession on.
		fromGuard []func(http.Handler) http.Handler
	}
	var found []route
	err := chi.Walk(router, func(method, path string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if !isSessionOnlyRoute(path) {
			return nil
		}
		for i, mw := range mws {
			if reflect.ValueOf(mw).Pointer() == guard {
				found = append(found, route{method, path, mws[i:]})
				return nil
			}
		}
		found = append(found, route{method: method, path: path})
		t.Errorf("%s %s is not behind RequireSession", method, path)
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
		"POST /api/v1/settings/self-backup/retire-key": false,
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

// TestSelfBackupRoutes_GuardRefusesWritingToken holds even on a release where
// tokens may write: for every self-backup and kit route, the middleware chain
// from RequireSession on is run with a request that already carries an
// authenticated admin token principal (as if every earlier check, the
// read-only one included, had let it through). It must answer 403
// api_token_forbidden for every method and never reach the handler.
func TestSelfBackupRoutes_GuardRefusesWritingToken(t *testing.T) {
	var router *chi.Mux
	newTestEnvWithConfig(t, func(c *RouterConfig) {
		router = NewRouter(*c)
	})
	guard := reflect.ValueOf(RequireSession).Pointer()
	n := 0
	err := chi.Walk(router, func(method, path string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if !isSessionOnlyRoute(path) {
			return nil
		}
		idx := -1
		for i, mw := range mws {
			if reflect.ValueOf(mw).Pointer() == guard {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Errorf("%s %s is not behind RequireSession", method, path)
			return nil
		}
		n++
		reached := false
		var h http.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
		for i := len(mws) - 1; i >= idx; i-- {
			h = mws[i](h)
		}
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, method} {
			reached = false
			ctx := context.WithValue(context.Background(), contextKeyUser, &auth.Claims{UserID: "00000000-0000-0000-0000-000000000001", Email: "token@test.local", Role: "admin"})
			ctx = context.WithValue(ctx, contextKeyAPIToken, &db.APIToken{Scope: "admin"})
			req := httptest.NewRequest(m, path, strings.NewReader(`{}`)).WithContext(ctx)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "api_token_forbidden") || reached {
				t.Errorf("%s %s (route %s) with a token principal: status %d, handler reached %v, body %s", m, path, method, rec.Code, reached, rec.Body.String())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 7 {
		t.Errorf("checked %d routes, want every self-backup and kit route (7)", n)
	}
}
