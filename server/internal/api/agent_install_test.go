package api

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// testAgentSecret is the agent secret of the test server.
const testAgentSecret = "test-agent-secret-0123456789abcdef"

func TestAgentInstall_Info(t *testing.T) {
	e := newTestEnvWithBaseURL(t, "https://backup.example.com")

	resp := e.get(t, "/api/v1/agents/install", e.adminToken(t))
	assertStatus(t, resp, http.StatusOK)
	var got agentInstallResponse
	decodeData(t, resp, &got)
	want := agentInstallResponse{
		ServerVersion: "0.0.0-test",
		PublicURL:     "https://backup.example.com",
		GRPCHost:      "",
		GRPCPort:      "9090",
		GRPCTLS:       grpcTLSInsecure,
		Enrollment:    enrollmentSharedSecret,
	}
	if got != want {
		t.Fatalf("install info = %+v, want %+v", got, want)
	}
}

func TestAgentInstall_InfoHoldsNoSecret(t *testing.T) {
	e := newTestEnv(t)
	resp := e.get(t, "/api/v1/agents/install", e.adminToken(t))
	defer func() { _ = resp.Body.Close() }()
	assertStatus(t, resp, http.StatusOK)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), testAgentSecret) {
		t.Fatal("the install info carries the agent secret")
	}
}

func TestAgentInstall_CredentialIsTheAgentSecretAndAudited(t *testing.T) {
	e := newTestEnv(t)

	resp := e.post(t, "/api/v1/agents/install/credential", e.adminToken(t), nil)
	assertStatus(t, resp, http.StatusOK)
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var got enrollmentCredentialResponse
	decodeData(t, resp, &got)
	if got.Kind != enrollmentSharedSecret || got.Value != testAgentSecret || got.ExpiresAt != nil {
		t.Fatalf("credential = %+v", got)
	}

	entries, _, err := e.deps.audit.List(t.Context(), repositories.AuditFilter{}, repositories.ListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.Action == "agent.enrollment_credential.read" {
			found = true
			if strings.Contains(entry.Details, testAgentSecret) {
				t.Error("the audit entry carries the secret")
			}
		}
	}
	if !found {
		t.Fatal("reading the credential left no audit entry")
	}
}

func TestAgentInstall_AdminsOnly(t *testing.T) {
	e := newTestEnv(t)
	user := e.userToken(t)

	resp := e.get(t, "/api/v1/agents/install", user)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusForbidden)

	resp = e.post(t, "/api/v1/agents/install/credential", user, nil)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusForbidden)

	resp = e.post(t, "/api/v1/agents/install/credential", "", nil)
	_ = resp.Body.Close()
	assertStatus(t, resp, http.StatusUnauthorized)
}

func TestGRPCTLSMode(t *testing.T) {
	if got := grpcTLSMode(RouterConfig{GRPCInsecure: true}); got != grpcTLSInsecure {
		t.Errorf("insecure: %q", got)
	}
	if got := grpcTLSMode(RouterConfig{}); got != grpcTLSCertificate {
		t.Errorf("certificate: %q", got)
	}
}
