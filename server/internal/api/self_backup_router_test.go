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

// scopedTokenAuthenticator accepts any API token and hands it the admin role
// and the given scope (ADR 0032), so the router's own scope check runs on
// it. The self-backup and recovery kit routes must refuse every scope, write
// included, which lets an admin token through every other route.
type scopedTokenAuthenticator struct{ scope string }

func (a scopedTokenAuthenticator) ValidateAPIToken(context.Context, string) (*auth.Claims, *db.APIToken, error) {
	return &auth.Claims{UserID: "00000000-0000-0000-0000-000000000001", Email: "token@test.local", Role: "admin"},
		&db.APIToken{Scope: a.scope}, nil
}

func isSessionOnlyRoute(route string) bool {
	return strings.HasPrefix(route, "/api/v1/settings/self-backup") ||
		strings.HasPrefix(route, "/api/v1/settings/recovery-kit")
}

// TestSelfBackupRoutes_NeverReachableWithAPIToken walks the real router: every
// self-backup and recovery kit route, present and future, must carry
// RequireSession, and a request with an admin's API token must be refused on
// each of them whatever its method and whatever the token's scope. A write
// token passes the scope check of every route, so what stops it must be the
// session-only guard; so must it for a GET, which every scope may make.
func TestSelfBackupRoutes_NeverReachableWithAPIToken(t *testing.T) {
	for _, scope := range []string{auth.APITokenScopeRead, auth.APITokenScopeOperate, auth.APITokenScopeWrite} {
		t.Run(scope, func(t *testing.T) { checkSelfBackupRoutesRefuseToken(t, scope) })
	}
}

func checkSelfBackupRoutesRefuseToken(t *testing.T, scope string) {
	var router *chi.Mux
	newTestEnvWithConfig(t, func(c *RouterConfig) {
		c.APITokenValidator = scopedTokenAuthenticator{scope}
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
		// No self-backup or kit route may be an operate route: that list
		// is for starting work on what is configured, and these are not.
		if apiTokenOperateRoutes[r.method+" "+r.path] {
			t.Errorf("%s %s is listed as an operate route", r.method, r.path)
		}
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
			t.Errorf("%s %s with an admin %s token: status %d, want 403", r.method, r.path, scope, resp.StatusCode)
		}
		// A GET passes the scope check of every token, and any method passes
		// it for a write token: what stops those must be the session-only
		// guard, not the scope or the role.
		if (r.method == http.MethodGet || scope == auth.APITokenScopeWrite) && !strings.Contains(string(body), "api_token_forbidden") {
			t.Errorf("%s %s with an admin %s token was not refused as a token: %s", r.method, r.path, scope, body)
		}
	}
}

// TestSelfBackupRoutes_GuardRefusesWritingToken holds even on a release where
// tokens may write: for every self-backup and kit route, the middleware chain
// from RequireSession on is run with a request that already carries an
// authenticated admin write token principal (as if every earlier check, the
// scope check included, had let it through). It must answer 403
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
			ctx = context.WithValue(ctx, contextKeyAPIToken, &db.APIToken{Scope: auth.APITokenScopeWrite})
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
