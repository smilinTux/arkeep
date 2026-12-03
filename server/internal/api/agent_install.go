package api

import (
	"net"
	"net/http"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// gRPC transport modes of the server, as the "Add agent" dialog needs them to
// write the agent's settings.
const (
	// grpcTLSAuto: the server's own CA; the agent enrolls over HTTP for its
	// certificate (ARKEEP_SERVER_HTTP_ADDR).
	grpcTLSAuto = "auto"
	// grpcTLSCertificate: a certificate given to the server; the agent may
	// need its CA (ARKEEP_GRPC_TLS_CA).
	grpcTLSCertificate = "certificate"
	// grpcTLSInsecure: no TLS (ARKEEP_GRPC_INSECURE=true on the agent).
	grpcTLSInsecure = "insecure"
)

// Ways a new agent proves it may join. Today every agent presents the shared
// secret. One-time enrollment tokens would add a kind, minted by the same
// credential endpoint, without changing the dialog's flow.
const enrollmentSharedSecret = "shared_secret"

// AgentInstallHandler serves the "Add agent" dialog (admins only): how this
// server is reached, so the dialog can fill in install commands, and the
// credential a new agent enrolls with.
type AgentInstallHandler struct {
	agentSecret   string
	grpcAddr      string
	grpcTLS       string
	publicURL     string
	serverVersion string
	auditRepo     repositories.AuditRepository
	logger        *zap.Logger
}

// NewAgentInstallHandler creates an AgentInstallHandler. grpcAddr is the gRPC
// listen address (":9090"); grpcTLS one of the grpcTLS* modes.
func NewAgentInstallHandler(agentSecret, grpcAddr, grpcTLS, publicURL, serverVersion string, auditRepo repositories.AuditRepository, logger *zap.Logger) *AgentInstallHandler {
	return &AgentInstallHandler{
		agentSecret:   agentSecret,
		grpcAddr:      grpcAddr,
		grpcTLS:       grpcTLS,
		publicURL:     publicURL,
		serverVersion: serverVersion,
		auditRepo:     auditRepo,
		logger:        logger.Named("agent_install_handler"),
	}
}

// agentInstallResponse is what a new agent needs to know about this server.
// It holds no secret: the credential has its own endpoint.
type agentInstallResponse struct {
	ServerVersion string `json:"server_version"`
	// PublicURL is ARKEEP_BASE_URL, "" when unset (the GUI then uses the
	// address it is served from).
	PublicURL string `json:"public_url"`
	// GRPCHost is the host of the gRPC listen address when it names one, ""
	// when it listens on every interface.
	GRPCHost string `json:"grpc_host"`
	GRPCPort string `json:"grpc_port"`
	GRPCTLS  string `json:"grpc_tls"`
	// Enrollment is the kind of credential the credential endpoint returns.
	Enrollment string `json:"enrollment"`
}

// Get handles GET /api/v1/agents/install.
func (h *AgentInstallHandler) Get(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(h.grpcAddr)
	if err != nil {
		// A listen address without a port is rejected at startup; report
		// the default rather than fail the dialog.
		host, port = "", "9090"
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = ""
	}
	Ok(w, agentInstallResponse{
		ServerVersion: h.serverVersion,
		PublicURL:     h.publicURL,
		GRPCHost:      host,
		GRPCPort:      port,
		GRPCTLS:       h.grpcTLS,
		Enrollment:    enrollmentSharedSecret,
	})
}

// enrollmentCredentialResponse is the credential a new agent enrolls with.
type enrollmentCredentialResponse struct {
	// Kind is enrollmentSharedSecret: Value is ARKEEP_AGENT_SECRET.
	Kind  string `json:"kind"`
	Value string `json:"value"`
	// ExpiresAt is when a one-time credential stops working; null for the
	// shared secret, which does not expire.
	ExpiresAt *string `json:"expires_at"`
}

// Credential handles POST /api/v1/agents/install/credential: the agent
// secret, for the admin to copy into a new agent's settings. Every read is
// audited. POST, so that no cache or prefetch keeps it.
func (h *AgentInstallHandler) Credential(w http.ResponseWriter, r *http.Request) {
	if h.agentSecret == "" {
		ErrNotFound(w)
		return
	}
	logAudit(r, h.auditRepo, h.logger, "agent.enrollment_credential.read", "agent", "", map[string]any{"kind": enrollmentSharedSecret})
	w.Header().Set("Cache-Control", "no-store")
	Ok(w, enrollmentCredentialResponse{Kind: enrollmentSharedSecret, Value: h.agentSecret})
}

// grpcTLSMode is the gRPC transport mode of the server, as main chose it: the
// auto PKI when it made one, else no TLS when asked, else a given certificate.
func grpcTLSMode(cfg RouterConfig) string {
	switch {
	case cfg.AutoCerts != nil:
		return grpcTLSAuto
	case cfg.GRPCInsecure:
		return grpcTLSInsecure
	default:
		return grpcTLSCertificate
	}
}
