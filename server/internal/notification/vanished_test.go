package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// TestNotifyExternalRemoval checks the external removal notifications as
// every channel gets them: the in-app notification, the webhook (type, text
// and payload) and a provider, which sends them with the job_failure priority.
func TestNotifyExternalRemoval(t *testing.T) {
	ctx := context.Background()
	destID := uuid.Must(uuid.NewV7())
	at := time.Date(2026, 12, 1, 3, 4, 5, 0, time.UTC)
	dest := ExternalRemovalDestination{ID: destID, Name: "nas", RetentionHeld: true}

	many := make([]VanishedSnapshot, 60)
	for i := range many {
		many[i] = VanishedSnapshot{ID: fmt.Sprintf("%064d", i), SnapshotAt: at.Add(time.Duration(i) * time.Hour)}
	}

	tests := []struct {
		name        string
		send        func(s *NotificationService) error
		wantType    string
		wantTitle   string
		wantInBody  []string
		wantPayload map[string]any
		wantIDs     int
	}{
		{
			name: "snapshots vanished",
			send: func(s *NotificationService) error {
				return s.NotifySnapshotsVanished(ctx, SnapshotsVanished{Destination: dest, Snapshots: []VanishedSnapshot{
					{ID: "0123456789abcdef", SnapshotAt: at},
					{ID: "fedcba9876543210", SnapshotAt: at.Add(time.Hour)},
				}})
			},
			wantType:  EventSnapshotsVanished,
			wantTitle: "Snapshots removed outside Arkeep: nas",
			wantInBody: []string{
				`2 snapshots of destination "nas", taken between 2026-12-01T03:04:05Z and 2026-12-01T04:04:05Z`,
				"without an Arkeep retention sweep or repair removing them: 01234567, fedcba98.",
				"Retention on this destination is held until an admin acknowledges the alert.",
			},
			wantPayload: map[string]any{
				"destination_id": destID.String(), "destination_name": "nas", "retention_held": true,
				"count": float64(2), "snapshot_ids_truncated": false,
				"oldest_snapshot_at": "2026-12-01T03:04:05Z", "newest_snapshot_at": "2026-12-01T04:04:05Z",
			},
			wantIDs: 2,
		},
		{
			name: "one snapshot vanished",
			send: func(s *NotificationService) error {
				return s.NotifySnapshotsVanished(ctx, SnapshotsVanished{Destination: dest, Snapshots: []VanishedSnapshot{
					{ID: "0123456789abcdef", SnapshotAt: at},
				}})
			},
			wantType:  EventSnapshotsVanished,
			wantTitle: "Snapshots removed outside Arkeep: nas",
			wantInBody: []string{
				`1 snapshot of destination "nas", taken at 2026-12-01T03:04:05Z, disappeared`,
				"without an Arkeep retention sweep or repair removing it: 01234567.",
			},
			wantPayload: map[string]any{
				"count": float64(1), "oldest_snapshot_at": "2026-12-01T03:04:05Z", "newest_snapshot_at": "2026-12-01T03:04:05Z",
			},
			wantIDs: 1,
		},
		{
			name: "snapshots of the same time vanished",
			send: func(s *NotificationService) error {
				return s.NotifySnapshotsVanished(ctx, SnapshotsVanished{Destination: dest, Snapshots: []VanishedSnapshot{
					{ID: "0123456789abcdef", SnapshotAt: at},
					{ID: "fedcba9876543210", SnapshotAt: at},
				}})
			},
			wantType:   EventSnapshotsVanished,
			wantTitle:  "Snapshots removed outside Arkeep: nas",
			wantInBody: []string{`2 snapshots of destination "nas", taken at 2026-12-01T03:04:05Z, disappeared`},
			wantIDs:    2,
		},
		{
			name: "many snapshots vanished",
			send: func(s *NotificationService) error {
				return s.NotifySnapshotsVanished(ctx, SnapshotsVanished{Destination: dest, Snapshots: many})
			},
			wantType:    EventSnapshotsVanished,
			wantTitle:   "Snapshots removed outside Arkeep: nas",
			wantInBody:  []string{"60 snapshots of destination", " and 50 more."},
			wantPayload: map[string]any{"count": float64(60), "snapshot_ids_truncated": true},
			wantIDs:     maxVanishedIDs,
		},
		{
			name: "repository shrunk",
			send: func(s *NotificationService) error {
				return s.NotifyRepositoryShrunk(ctx, RepositoryShrunk{
					Destination:   ExternalRemovalDestination{ID: destID, Name: "nas"},
					PreviousBytes: 1000 << 20, PreviousAt: at, Bytes: 250 << 20,
				})
			},
			wantType:  EventRepositoryShrunk,
			wantTitle: "Repository shrank outside Arkeep: nas",
			wantInBody: []string{
				`The repository of destination "nas" shrank by 75%, from 1000.0 MB to 250.0 MB, since 2026-12-01T03:04:05Z, ` +
					"without an Arkeep retention sweep or repair in between.",
			},
			wantPayload: map[string]any{
				"destination_id": destID.String(), "retention_held": false,
				"previous_size_bytes": float64(1000 << 20), "size_bytes": float64(250 << 20),
				"previous_measured_at": "2026-12-01T03:04:05Z", "drop_percent": float64(75),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, gdb := newTestService(t)
			users := repositories.NewUserRepository(gdb)
			notifs := repositories.NewNotificationRepository(gdb)

			var mu sync.Mutex
			var webhooks []webhookPayload
			hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p webhookPayload
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &p)
				mu.Lock()
				webhooks = append(webhooks, p)
				mu.Unlock()
			}))
			t.Cleanup(hook.Close)
			var priorities []float64
			gotify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Priority float64 `json:"priority"`
				}
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &body)
				mu.Lock()
				priorities = append(priorities, body.Priority)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"id":1}`))
			}))
			t.Cleanup(gotify.Close)

			admin := &db.User{Email: "admin@test.local", DisplayName: "Admin", Role: "admin", IsActive: true}
			if err := users.Create(ctx, admin); err != nil {
				t.Fatalf("create admin: %v", err)
			}
			setSettings(t, repositories.NewSettingsRepository(gdb), map[string]string{
				KeyWebhookURL: hook.URL, KeyWebhookEnabled: "true", KeyEmailEnabled: "false",
			})
			provider := gotifyProvider(t, gotify.URL, true)
			provider.PriorityJobFailure, provider.PriorityJobSuccess = "9", "2"
			if err := repositories.NewNotificationProviderRepository(gdb).Create(ctx, provider); err != nil {
				t.Fatalf("create provider: %v", err)
			}

			if err := tt.send(svc); err != nil {
				t.Fatalf("notify: %v", err)
			}

			list, _, err := notifs.ListByUser(ctx, admin.ID, repositories.NotificationFilter{}, repositories.ListOptions{Limit: 10})
			if err != nil || len(list) != 1 {
				t.Fatalf("in-app notifications = %v, %v; want one", list, err)
			}
			n := list[0]
			if n.Type != tt.wantType || n.Title != tt.wantTitle {
				t.Errorf("notification = %q %q; want type %q, title %q", n.Type, n.Title, tt.wantType, tt.wantTitle)
			}
			for _, want := range tt.wantInBody {
				if !strings.Contains(n.Body, want) {
					t.Errorf("body %q does not contain %q", n.Body, want)
				}
			}

			mu.Lock()
			defer mu.Unlock()
			if len(webhooks) != 1 {
				t.Fatalf("webhook requests = %d, want 1", len(webhooks))
			}
			wh := webhooks[0]
			if wh.Type != tt.wantType || wh.Title != tt.wantTitle || wh.Body != n.Body {
				t.Errorf("webhook = %+v; want type %q and the notification's title and text", wh, tt.wantType)
			}
			for k, want := range tt.wantPayload {
				if got := wh.Payload[k]; got != want {
					t.Errorf("webhook payload[%s] = %v, want %v", k, got, want)
				}
			}
			if ids, _ := wh.Payload["snapshot_ids"].([]any); len(ids) != tt.wantIDs {
				t.Errorf("webhook snapshot_ids = %d, want %d", len(ids), tt.wantIDs)
			}
			if len(priorities) != 1 || priorities[0] != 9 {
				t.Errorf("provider priorities = %v, want [9] (the job_failure priority)", priorities)
			}
		})
	}
}
