import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '@/services/api'
import type { Notification } from '@/types'
import { useNotificationStore } from './notification'

vi.mock('@/services/api', () => ({ api: vi.fn() }))

function n(id: string, read = false): Notification {
  return { id, type: 'job_failure', title: id, body: '', payload: '{}', read_at: read ? '2026-12-01T00:00:00Z' : null, created_at: '2026-12-01T00:00:00Z' }
}

describe('notification store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(api).mockReset()
  })

  it('takes the unread count from the server, not from the loaded items', async () => {
    vi.mocked(api).mockResolvedValue({ data: { items: [n('1'), n('2', true)], total: 59, unread: 41 } })
    const store = useNotificationStore()
    await store.fetchRecent()
    expect(store.unreadCount).toBe(41)
    expect(store.total).toBe(59)
  })

  it('counts the loaded items against an older server without the count', async () => {
    vi.mocked(api).mockResolvedValue({ data: { items: [n('1'), n('2', true)], total: 2 } })
    const store = useNotificationStore()
    await store.fetchRecent()
    expect(store.unreadCount).toBe(1)
  })

  it('lowers the count when notifications are read, held or not', async () => {
    vi.mocked(api).mockResolvedValueOnce({ data: { items: [n('1'), n('2', true)], total: 30, unread: 10 } })
    const store = useNotificationStore()
    await store.fetchRecent()
    vi.mocked(api).mockResolvedValue(undefined)
    await store.markRead(['1', '2', 'elsewhere'])
    // '1' was unread, '2' was already read, 'elsewhere' is not held and unread.
    expect(store.unreadCount).toBe(8)
    expect(store.items[0]!.read_at).not.toBeNull()
    await store.markAllRead()
    expect(store.unreadCount).toBe(0)
  })

  it('keeps the payload of a pushed notification and counts it unread', () => {
    const store = useNotificationStore()
    store.prependFromWS({ id: 'w1', type: 'job_failure', title: 't', body: 'b', payload: { job_id: 'j1' }, created_at: '2026-12-01T00:00:00Z' })
    store.prependFromWS({ id: 'w1', type: 'job_failure', title: 't', body: 'b', payload: { job_id: 'j1' }, created_at: '2026-12-01T00:00:00Z' })
    expect(store.items).toHaveLength(1)
    expect(JSON.parse(store.items[0]!.payload)).toEqual({ job_id: 'j1' })
    expect(store.unreadCount).toBe(1)
  })
})
