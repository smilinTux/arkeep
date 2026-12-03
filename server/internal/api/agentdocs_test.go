package api

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-chi/chi/v5"
)

// TestAgentDocsServedWithoutAuth checks that /llms.txt and the OpenAPI
// document are public, have the right content type and are the embedded
// files.
func TestAgentDocsServedWithoutAuth(t *testing.T) {
	e := newTestEnv(t)
	// The GUI catch-all is mounted last, as in main.go: it must not take
	// these paths over.
	MountGUI(e.router, fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}})
	for _, tt := range []struct {
		path, contentType string
		want              []byte
	}{
		{"/llms.txt", "text/plain; charset=utf-8", llmsTxt},
		{"/api/v1/openapi.json", "application/json", openAPISpec},
	} {
		t.Run(tt.path, func(t *testing.T) {
			resp := e.get(t, tt.path, "")
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 without credentials", tt.path, resp.StatusCode)
			}
			if got := resp.Header.Get("Content-Type"); got != tt.contentType {
				t.Errorf("Content-Type = %q, want %q", got, tt.contentType)
			}
			if string(body) != string(tt.want) || len(body) == 0 {
				t.Errorf("GET %s did not serve the embedded file", tt.path)
			}
		})
	}
}

// TestLLMsTxtFollowsTheConvention checks the llms.txt structure: an H1 title,
// a blockquote summary, and a link to the OpenAPI document.
func TestLLMsTxtFollowsTheConvention(t *testing.T) {
	lines := strings.Split(string(llmsTxt), "\n")
	if !strings.HasPrefix(lines[0], "# ") {
		t.Errorf("first line %q is not an H1 title", lines[0])
	}
	if len(lines) < 3 || !strings.HasPrefix(lines[2], "> ") {
		t.Errorf("no blockquote summary after the title")
	}
	if !strings.Contains(string(llmsTxt), "/api/v1/openapi.json") {
		t.Errorf("llms.txt does not link the OpenAPI document")
	}
}

// registeredRoutes returns the router's routes as "METHOD /pattern", with
// every path parameter written {}.
func registeredRoutes(t *testing.T) map[string]bool {
	t.Helper()
	routes := make(map[string]bool)
	err := chi.Walk(newTestEnv(t).router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes[method+" "+normalizeRoute(route)] = true
		return nil
	})
	if err != nil {
		t.Fatalf("walk routes: %v", err)
	}
	return routes
}

var pathParam = regexp.MustCompile(`\{[^}]*\}`)

// normalizeRoute writes every path parameter {} and drops the trailing slash
// chi.Walk reports for some mounted routes.
func normalizeRoute(route string) string {
	route = pathParam.ReplaceAllString(route, "{}")
	if len(route) > 1 {
		route = strings.TrimSuffix(route, "/")
	}
	return route
}

// llmsEndpoint matches an endpoint written in llms.txt as `METHOD /api/v1/...`
// or `METHOD $ARKEEP/api/v1/...` (in a curl line, the method follows -X).
var llmsEndpoint = regexp.MustCompile("(GET|POST|PUT|PATCH|DELETE) [\"`]?(?:\\$ARKEEP)?(/api/v1/[^\\s\"`?]*)")

// TestLLMsTxtEndpointsExist checks that every endpoint llms.txt documents is
// a registered route, so the guide cannot point an agent at a path that does
// not exist.
func TestLLMsTxtEndpointsExist(t *testing.T) {
	routes := registeredRoutes(t)
	// Placeholders in examples (<policy id>) stand for a path parameter.
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(string(llmsTxt), "{}")
	found := 0
	for _, m := range llmsEndpoint.FindAllStringSubmatch(text, -1) {
		found++
		if key := m[1] + " " + normalizeRoute(m[2]); !routes[key] {
			t.Errorf("llms.txt documents %s, which is not a registered route", key)
		}
	}
	// curl lines without -X are GET requests.
	for _, m := range regexp.MustCompile(`curl -s "\$ARKEEP(/api/v1/[^"?]*)`).FindAllStringSubmatch(text, -1) {
		found++
		if key := "GET " + normalizeRoute(m[1]); !routes[key] {
			t.Errorf("llms.txt calls %s, which is not a registered route", key)
		}
	}
	if found < 30 {
		t.Errorf("found only %d endpoints in llms.txt; the pattern no longer matches how it writes them", found)
	}
}

// TestOpenAPISpecMatchesRouter checks that the OpenAPI document parses, and
// that every operation in it is a registered route.
func TestOpenAPISpecMatchesRouter(t *testing.T) {
	var spec struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.json does not parse: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.") {
		t.Errorf("openapi = %q, want 3.x", spec.OpenAPI)
	}
	routes := registeredRoutes(t)
	methods := []string{"get", "post", "put", "patch", "delete"}
	ops := 0
	for path, item := range spec.Paths {
		for key := range item {
			if key == "parameters" || key == "summary" || key == "description" {
				continue
			}
			if !slices.Contains(methods, key) {
				t.Errorf("openapi.json %s: unexpected key %q", path, key)
				continue
			}
			ops++
			if route := strings.ToUpper(key) + " " + normalizeRoute(path); !routes[route] {
				t.Errorf("openapi.json documents %s, which is not a registered route", route)
			}
		}
	}
	if ops == 0 {
		t.Fatal("openapi.json documents no operation")
	}
}

// TestOpenAPISpecCoversLLMsTxt checks that every endpoint llms.txt lists as a
// bullet has an operation in the OpenAPI document, so the two describe the
// same API.
func TestOpenAPISpecCoversLLMsTxt(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.json does not parse: %v", err)
	}
	documented := make(map[string]bool)
	for path, item := range spec.Paths {
		for method := range item {
			documented[strings.ToUpper(method)+" "+normalizeRoute(path)] = true
		}
	}
	bullet := regexp.MustCompile("(?m)^- `(GET|POST|PUT|PATCH|DELETE) (/api/v1/[^`?]*)`")
	for _, m := range bullet.FindAllStringSubmatch(string(llmsTxt), -1) {
		if key := m[1] + " " + normalizeRoute(m[2]); !documented[key] {
			t.Errorf("llms.txt lists %s, which openapi.json does not describe", key)
		}
	}
}

// TestOpenAPISpecOperateScopeMatchesTokens checks that the operations the
// OpenAPI document says an operate token may call are exactly the routes
// Authenticate lets an operate token through (apiTokenOperateRoutes, ADR
// 0032), so the documented scopes cannot drift from the enforced ones.
func TestOpenAPISpecOperateScopeMatchesTokens(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.json does not parse: %v", err)
	}
	documented := make(map[string]bool)
	for path, item := range spec.Paths {
		for method, raw := range item {
			var op struct {
				Description string `json:"description"`
			}
			if json.Unmarshal(raw, &op) == nil && strings.Contains(op.Description, "operate or write API token") {
				documented[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	for route := range apiTokenOperateRoutes {
		if !documented[route] {
			t.Errorf("an operate token may call %s, but openapi.json does not say so", route)
		}
	}
	for route := range documented {
		if !apiTokenOperateRoutes[route] {
			t.Errorf("openapi.json says an operate token may call %s, but it needs write", route)
		}
	}
}
