import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Notification, User } from '@/types'
import NotificationBell from './NotificationBell.vue'

vi.mock('@/services/api', () => ({ api: vi.fn() }))
vi.mock('@/services/websocket', () => ({ useWebSocket: vi.fn() }))

function n(id: string, type: string, payload: Record<string, unknown>, read = false): Notification {
  return { id, type, title: `title ${id}`, body: `body ${id}`, payload: JSON.stringify(payload), read_at: read ? '2026-12-01T00:00:00Z' : null, created_at: '2026-12-01T00:00:00Z' }
}

async function mountBell(items: Notification[], unread: number) {
  vi.mocked(api).mockReset()
  vi.mocked(api).mockImplementation(((url: string) => url.startsWith('/api/v1/notifications?')
    ? Promise.resolve({ data: { items, total: items.length + 40, unread } })
    : Promise.resolve(undefined)) as never)
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
  const mounted = await mountPage(NotificationBell, { pinia, attachTo: document.body })
  return mounted
}

async function openBell(wrapper: Awaited<ReturnType<typeof mountBell>>['wrapper']) {
  await wrapper.find('[data-testid="notification-bell"]').trigger('click')
  await flushPromises()
}

describe('NotificationBell', () => {
  afterEach(() => { document.body.innerHTML = '' })

  it('shows the true unread count, capped at 99+', async () => {
    const { wrapper } = await mountBell([n('1', 'job_failure', {})], 140)
    expect(wrapper.find('[data-testid="notification-badge"]').text()).toBe('99+')
    expect(wrapper.find('[data-testid="notification-bell"]').attributes('aria-label')).toBe('Notifications, 140 unread')
  })

  it('collapses repeats, and filters to unread', async () => {
    const { wrapper } = await mountBell([
      n('1', 'agent_offline', { agent_id: 'a1', agent_name: 'laptop-ana' }),
      n('2', 'agent_offline', { agent_id: 'a1', agent_name: 'laptop-ana' }),
      n('3', 'job_success', { job_id: 'j1' }, true),
    ], 2)
    await openBell(wrapper)
    expect(document.querySelector('[data-testid="notification-1"]')).not.toBeNull()
    expect(document.querySelector('[data-testid="notification-2"]')).toBeNull()
    expect(document.querySelector('[data-testid="notification-3"]')).not.toBeNull()
    expect(document.querySelector('[data-testid="notification-count"]')!.textContent!.trim()).toBe('2 times')
    ;(document.querySelector('[data-testid="notification-view-unread"]') as HTMLElement).click()
    await flushPromises()
    expect(document.querySelector('[data-testid="notification-3"]')).toBeNull()
    expect(document.querySelector('[data-testid="notification-1"]')).not.toBeNull()
  })

  it('opens the object and marks the run read', async () => {
    const { wrapper, router } = await mountBell([
      n('1', 'job_failure', { job_id: 'j1', policy_id: 'p1', policy_name: 'Web' }),
    ], 1)
    await openBell(wrapper)
    ;(document.querySelector('[data-testid="notification-title"]') as HTMLElement).click()
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/notifications/1/read', { method: 'PATCH' })
    expect(router.push).toHaveBeenCalledWith('/jobs/j1')
  })

  it('says when everything is read', async () => {
    const { wrapper } = await mountBell([n('1', 'job_success', {}, true)], 0)
    await openBell(wrapper)
    ;(document.querySelector('[data-testid="notification-view-unread"]') as HTMLElement).click()
    await flushPromises()
    expect(document.querySelector('[data-testid="notification-empty"]')!.textContent).toContain('You are all caught up')
  })

  it('marks an incomplete restore test as a warning', async () => {
    const { wrapper } = await mountBell([n('1', 'restore_test_incomplete', { job_id: 'j1' })], 1)
    await openBell(wrapper)
    const row = document.querySelector('[data-testid="notification-1"]')!
    expect(row.querySelector('.lucide-triangle-alert.text-status-warning, .text-status-warning .lucide-triangle-alert')).not.toBeNull()
  })
})
