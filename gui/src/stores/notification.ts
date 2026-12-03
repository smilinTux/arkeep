// notification.ts — Pinia store for in-app notification state.
//
// Responsibilities:
//   - Fetch the most recent notifications on mount via REST
//   - Accept real-time notifications pushed over WebSocket
//   - Track the unread count for the bell badge
//   - Expose markRead / markAllRead actions
//
// The store holds the latest items shown in the bell. The unread count is the
// server's count of every unread notification, not only the loaded ones; the
// Notifications page (pages/notifications) pages through the rest and keeps
// the count in step through markRead.

import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '@/services/api'
import type { Notification, ApiResponse, WSNotificationPayload } from '@/types'

export interface ListNotificationsResponse {
  items: Notification[]
  total: number
  // Every unread notification of the user, whatever the filter. Absent from
  // servers older than the notification centre.
  unread?: number
}

export const MAX_ITEMS = 20

export const useNotificationStore = defineStore('notification', () => {
  // ─── State ──────────────────────────────────────────────────────────────────

  const items = ref<Notification[]>([])
  const total = ref(0)
  const unreadCount = ref(0)
  const loading = ref(false)

  // ─── Actions ──────────────────────────────────────────────────────────────────

  async function fetchRecent(): Promise<void> {
    loading.value = true
    try {
      const res = await api<ApiResponse<ListNotificationsResponse>>(
        `/api/v1/notifications?limit=${MAX_ITEMS}&offset=0`,
      )
      items.value = res.data.items ?? []
      total.value = res.data.total ?? 0
      unreadCount.value = res.data.unread ?? items.value.filter((n) => n.read_at === null).length
    } catch (err) {
      console.warn('[notifications] failed to fetch', err)
    } finally {
      loading.value = false
    }
  }

  // markRead marks notifications read. wasUnread says whether they were
  // unread, for those the store does not hold (the Notifications page lists
  // more than the bell).
  async function markRead(ids: string | string[], wasUnread = true): Promise<boolean> {
    const list = Array.isArray(ids) ? ids : [ids]
    try {
      await Promise.all(list.map((id) => api(`/api/v1/notifications/${id}/read`, { method: 'PATCH' })))
    } catch (err) {
      console.warn('[notifications] failed to mark read', err)
      return false
    }
    const now = new Date().toISOString()
    let changed = 0
    for (const id of list) {
      const n = items.value.find((x) => x.id === id)
      if (n) {
        if (n.read_at === null) changed++
        n.read_at = n.read_at ?? now
      } else if (wasUnread) {
        changed++
      }
    }
    unreadCount.value = Math.max(0, unreadCount.value - changed)
    return true
  }

  async function markAllRead(): Promise<boolean> {
    try {
      await api('/api/v1/notifications/read-all', { method: 'PATCH' })
    } catch (err) {
      console.warn('[notifications] failed to mark all read', err)
      return false
    }
    const now = new Date().toISOString()
    items.value.forEach((n) => {
      if (!n.read_at) n.read_at = now
    })
    unreadCount.value = 0
    return true
  }

  // prependFromWS is called when a WebSocket notification message arrives.
  // It adds the new notification to the front of the list, deduplicating
  // by ID and capping the list at MAX_ITEMS.
  function prependFromWS(payload: WSNotificationPayload): void {
    if (items.value.some((n) => n.id === payload.id)) return

    items.value.unshift({
      id: payload.id,
      type: payload.type,
      title: payload.title,
      body: payload.body,
      // Kept, as the REST API sends it, so the item links to its object.
      payload: JSON.stringify(payload.payload ?? {}),
      read_at: null,
      created_at: payload.created_at,
    })
    total.value++
    unreadCount.value++

    if (items.value.length > MAX_ITEMS) {
      items.value.pop()
    }
  }

  return {
    items,
    total,
    loading,
    unreadCount,
    fetchRecent,
    markRead,
    markAllRead,
    prependFromWS,
  }
})
