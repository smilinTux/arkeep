package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/auth"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
)

// wsJobReader reads a job, to tell whether a job:<id> topic may be
// subscribed to.
type wsJobReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (*db.Job, error)
}

// WSHandler handles the WebSocket upgrade endpoint GET /api/v1/ws.
// Authentication uses a JWT passed as the `token` query parameter instead of
// the Authorization header — browsers cannot set custom headers on WebSocket
// connections opened via the native WebSocket API.
//
// Topic subscription is declared at connection time via the `topics` query
// parameter. The notifications:<user_id> topic is always added automatically
// from the JWT claims so the client does not need to know its own user ID.
//
// Example connection URL:
//
//	ws://host/api/v1/ws?token=<jwt>&topics=job:uuid1,agent:uuid2
type WSHandler struct {
	hub       *websocket.Hub
	validator auth.TokenValidator
	logger    *zap.Logger
	// jobs, when set, keeps a non-admin from subscribing to the job:<id>
	// topic of a server self-backup job (its status and log lines).
	jobs wsJobReader
}

// NewWSHandler creates a new WSHandler.
// validator should be *auth.AuthService so that revoked tokens are rejected.
func NewWSHandler(hub *websocket.Hub, validator auth.TokenValidator, logger *zap.Logger) *WSHandler {
	return &WSHandler{
		hub:       hub,
		validator: validator,
		logger:    logger.Named("ws_handler"),
	}
}

// ServeWS handles GET /api/v1/ws.
// It authenticates the request, builds the topic list, upgrades the connection,
// and starts the client read/write pumps. The handler blocks until the
// connection closes — this is expected for WebSocket handlers.
func (h *WSHandler) ServeWS(w http.ResponseWriter, r *http.Request) {
	// --- Authentication ---
	// JWT is passed as a query parameter because the browser WebSocket API
	// does not support custom headers. The token has the same short TTL
	// (15 min) as Bearer tokens — clients must reconnect with a fresh token
	// after expiry.
	tokenStr := r.URL.Query().Get("token")
	if tokenStr == "" {
		ErrUnauthorized(w)
		return
	}

	claims, err := h.validator.ValidateAccessToken(tokenStr)
	if err != nil {
		ErrUnauthorized(w)
		return
	}

	// --- Topic resolution ---
	topics := connectionTopics(h.resolveTopics(r, claims), claims.Role)

	// --- Upgrade & run ---
	client, err := websocket.NewClient(h.hub, w, r, topics, h.logger)
	if err != nil {
		// Upgrade failure is already logged by gorilla; no need to log again.
		// The response has already been written by the upgrader on error.
		h.logger.Warn("ws: upgrade failed",
			zap.String("user_id", claims.UserID),
			zap.Error(err),
		)
		return
	}

	h.logger.Info("ws: client connected",
		zap.String("user_id", claims.UserID),
		zap.String("remote_addr", r.RemoteAddr),
		zap.Strings("topics", topics),
	)

	// Run blocks until the connection closes. readPump and writePump handle
	// cleanup and hub unregistration internally.
	client.Run()

	h.logger.Info("ws: client disconnected",
		zap.String("user_id", claims.UserID),
		zap.String("remote_addr", r.RemoteAddr),
	)
}

// connectionTopics adds the topics a connection receives without asking to
// the ones resolveTopics resolved: the changes topic, on which the server
// announces what changed so the GUI refreshes the pages showing it, and for
// an admin the admin changes topic. Every client hears every change of its
// topics and filters by type itself: the messages only carry types and IDs of
// objects its role can read (users and audit log entries only reach admins).
// The role is the one of the access token the connection opened with.
func connectionTopics(topics []string, role string) []string {
	topics = append(topics, websocket.ChangesTopic)
	if role == "admin" {
		topics = append(topics, websocket.AdminChangesTopic)
	}
	return topics
}

// resolveTopics builds the final topic list for a client connection.
// It combines:
//  1. Explicit topics from the `topics` query parameter (comma-separated).
//  2. The notifications:<user_id> topic, always added automatically from JWT.
//
// Unknown or malformed topic strings are silently ignored — the client will
// simply never receive messages for topics that do not exist. A notification
// topic in the query is dropped: a client only ever receives its own
// notifications, never another user's.
func (h *WSHandler) resolveTopics(r *http.Request, claims *auth.Claims) []string {
	seen := make(map[string]struct{})
	var topics []string

	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		if _, exists := seen[t]; !exists {
			seen[t] = struct{}{}
			topics = append(topics, t)
		}
	}

	// Always subscribe to the user's own notification channel.
	add("notifications:" + claims.UserID)

	// Optional explicit topics from query parameter.
	if raw := r.URL.Query().Get("topics"); raw != "" {
		for _, t := range strings.Split(raw, ",") {
			// Notifications are only ever the user's own, and the changes
			// topics are given by role in connectionTopics.
			t = strings.TrimSpace(t)
			if strings.HasPrefix(t, "notifications:") || t == websocket.ChangesTopic || t == websocket.AdminChangesTopic {
				continue
			}
			if !h.jobTopicAllowed(r.Context(), t, claims) {
				h.logger.Warn("ws: refused a server backup job topic", zap.String("user_id", claims.UserID), zap.String("topic", t))
				continue
			}
			add(t)
		}
	}

	return topics
}

// jobTopicAllowed reports whether claims may subscribe to topic. Only a
// job:<id> topic of a server self-backup job is restricted, to admins, like
// the job itself (seesServerBackupJobs); a job that cannot be read is
// refused too. A WebSocket connection is always a session: it authenticates
// with an access token, never an API token.
func (h *WSHandler) jobTopicAllowed(ctx context.Context, topic string, claims *auth.Claims) bool {
	raw, ok := strings.CutPrefix(topic, "job:")
	if !ok || h.jobs == nil || claims.Role == "admin" {
		return true
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return true // no job has this ID
	}
	job, err := h.jobs.GetByID(ctx, id)
	if errors.Is(err, repositories.ErrNotFound) {
		return true
	}
	return err == nil && job.Type != selfbackup.JobType
}
