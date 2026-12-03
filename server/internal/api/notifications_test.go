package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// createDBNotification inserts a notification for the given userID directly.
func createDBNotification(t *testing.T, deps *testDeps, userID uuid.UUID) *db.Notification {
	t.Helper()
	n := &db.Notification{
		UserID:  userID,
		Type:    "job_success",
		Title:   "Backup completed",
		Body:    "Policy ran successfully.",
		Payload: "{}",
	}
	if err := deps.notifs.Create(context.Background(), n); err != nil {
		t.Fatalf("createDBNotification: %v", err)
	}
	return n
}

func TestNotificationHandler_List(t *testing.T) {
	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/notifications", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})

	t.Run("returns empty list for user with no notifications", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/notifications", e.userToken(t))
		assertStatus(t, resp, http.StatusOK)

		var data struct {
			Items []any `json:"items"`
			Total int64 `json:"total"`
		}
		decodeData(t, resp, &data)
		if data.Total != 0 {
			t.Errorf("total = %d, want 0", data.Total)
		}
	})

	t.Run("returns notifications scoped to authenticated user", func(t *testing.T) {
		e := newTestEnv(t)
		userID := createDBUser(t, e.deps, "notif-user@example.com", "user")
		token := e.tokenForUser(t, userID, "user")

		createDBNotification(t, e.deps, userID)
		createDBNotification(t, e.deps, userID)
		// Notification for a different user — should not appear.
		otherID := createDBUser(t, e.deps, "other-notif@example.com", "user")
		createDBNotification(t, e.deps, otherID)

		resp := e.get(t, "/api/v1/notifications", token)
		assertStatus(t, resp, http.StatusOK)

		var data struct {
			Items []any `json:"items"`
			Total int64 `json:"total"`
		}
		decodeData(t, resp, &data)
		if data.Total != 2 {
			t.Errorf("total = %d, want 2 (scoped to user)", data.Total)
		}
	})
}

func TestNotificationHandler_ListFilters(t *testing.T) {
	type listData struct {
		Items []struct {
			Type   string  `json:"type"`
			ReadAt *string `json:"read_at"`
		} `json:"items"`
		Total  int64 `json:"total"`
		Unread int64 `json:"unread"`
	}

	// seed gives a user two unread failures, one unread agent alert and one
	// read success.
	seed := func(t *testing.T, e *testEnv) string {
		t.Helper()
		userID := createDBUser(t, e.deps, "filters@example.com", "user")
		for _, typ := range []string{"job_failure", "job_failure", "agent_offline", "job_success"} {
			n := createDBNotification(t, e.deps, userID)
			n.Type = typ
			if err := e.deps.gdb.Save(n).Error; err != nil {
				t.Fatalf("save notification: %v", err)
			}
			if typ == "job_success" {
				if err := e.deps.notifs.MarkAsRead(context.Background(), n.ID); err != nil {
					t.Fatalf("MarkAsRead: %v", err)
				}
			}
		}
		return e.tokenForUser(t, userID, "user")
	}

	t.Run("counts every unread notification, whatever the page size", func(t *testing.T) {
		e := newTestEnv(t)
		token := seed(t, e)
		resp := e.get(t, "/api/v1/notifications?limit=1", token)
		assertStatus(t, resp, http.StatusOK)
		var data listData
		decodeData(t, resp, &data)
		if len(data.Items) != 1 || data.Total != 4 || data.Unread != 3 {
			t.Errorf("items=%d total=%d unread=%d, want 1, 4, 3", len(data.Items), data.Total, data.Unread)
		}
	})

	t.Run("keeps unread notifications", func(t *testing.T) {
		e := newTestEnv(t)
		token := seed(t, e)
		resp := e.get(t, "/api/v1/notifications?unread=true", token)
		assertStatus(t, resp, http.StatusOK)
		var data listData
		decodeData(t, resp, &data)
		if data.Total != 3 {
			t.Errorf("total = %d, want 3", data.Total)
		}
		for _, it := range data.Items {
			if it.ReadAt != nil {
				t.Errorf("read notification %s listed as unread", it.Type)
			}
		}
	})

	t.Run("keeps the given event types", func(t *testing.T) {
		e := newTestEnv(t)
		token := seed(t, e)
		resp := e.get(t, "/api/v1/notifications?type=agent_offline,job_success", token)
		assertStatus(t, resp, http.StatusOK)
		var data listData
		decodeData(t, resp, &data)
		if data.Total != 2 || data.Unread != 3 {
			t.Errorf("total=%d unread=%d, want 2 and 3 (unread ignores the filter)", data.Total, data.Unread)
		}
		for _, it := range data.Items {
			if it.Type != "agent_offline" && it.Type != "job_success" {
				t.Errorf("unexpected type %s", it.Type)
			}
		}
	})

	t.Run("refuses a malformed filter", func(t *testing.T) {
		e := newTestEnv(t)
		token := seed(t, e)
		resp := e.get(t, "/api/v1/notifications?unread=maybe", token)
		assertStatus(t, resp, http.StatusBadRequest)
		resp = e.get(t, "/api/v1/notifications?type="+strings.Repeat("x,", maxNotificationTypes+1), token)
		assertStatus(t, resp, http.StatusBadRequest)
	})
}

func TestNotificationHandler_MarkAsRead(t *testing.T) {
	t.Run("marks notification as read", func(t *testing.T) {
		e := newTestEnv(t)
		userID := createDBUser(t, e.deps, "reader@example.com", "user")
		token := e.tokenForUser(t, userID, "user")

		n := createDBNotification(t, e.deps, userID)

		resp := e.patch(t, "/api/v1/notifications/"+n.ID.String()+"/read", token, nil)
		assertStatus(t, resp, http.StatusNoContent)
	})

	t.Run("returns 404 for non-existent notification", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.patch(t, "/api/v1/notifications/00000000-0000-0000-0000-000000000001/read",
			e.userToken(t), nil)
		assertStatus(t, resp, http.StatusNotFound)
	})

	t.Run("returns 404 when notification belongs to another user", func(t *testing.T) {
		e := newTestEnv(t)
		// Create notification owned by a different user.
		otherID := createDBUser(t, e.deps, "other-owner@example.com", "user")
		n := createDBNotification(t, e.deps, otherID)

		resp := e.patch(t, "/api/v1/notifications/"+n.ID.String()+"/read",
			e.userToken(t), nil)
		assertStatus(t, resp, http.StatusNotFound)
	})

	t.Run("returns 400 for malformed UUID", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.patch(t, "/api/v1/notifications/not-a-uuid/read", e.userToken(t), nil)
		assertStatus(t, resp, http.StatusBadRequest)
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.patch(t, "/api/v1/notifications/00000000-0000-0000-0000-000000000001/read", "", nil)
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}

func TestNotificationHandler_MarkAllAsRead(t *testing.T) {
	t.Run("marks all notifications as read", func(t *testing.T) {
		e := newTestEnv(t)
		userID := createDBUser(t, e.deps, "markall@example.com", "user")
		token := e.tokenForUser(t, userID, "user")

		createDBNotification(t, e.deps, userID)
		createDBNotification(t, e.deps, userID)

		resp := e.patch(t, "/api/v1/notifications/read-all", token, nil)
		assertStatus(t, resp, http.StatusNoContent)
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.patch(t, "/api/v1/notifications/read-all", "", nil)
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}

func TestNotificationHandler_ListDeliveryQueue(t *testing.T) {
	t.Run("admin can list delivery queue", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/notifications/queue", e.adminToken(t))
		assertStatus(t, resp, http.StatusOK)

		var data struct {
			Items []any `json:"items"`
			Total int64 `json:"total"`
		}
		decodeData(t, resp, &data)
		if data.Total != 0 {
			t.Errorf("total = %d, want 0", data.Total)
		}
	})

	t.Run("returns 400 for invalid status filter", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/notifications/queue?status=unknown", e.adminToken(t))
		assertStatus(t, resp, http.StatusBadRequest)
	})

	t.Run("accepts valid status filters", func(t *testing.T) {
		for _, status := range []string{"pending", "sent", "exhausted"} {
			e := newTestEnv(t)
			resp := e.get(t, "/api/v1/notifications/queue?status="+status, e.adminToken(t))
			assertStatus(t, resp, http.StatusOK)
		}
	})

	t.Run("returns 401 without token", func(t *testing.T) {
		e := newTestEnv(t)
		resp := e.get(t, "/api/v1/notifications/queue", "")
		assertStatus(t, resp, http.StatusUnauthorized)
	})
}
