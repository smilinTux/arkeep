import { describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Notification, User } from '@/types'
import NotificationsPage from './NotificationsPage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

function n(id: string, type: string, payload: Record<string, unknown>, read = false): Notification {
  return { id, type, title: `title ${id}`, body: 'body', payload: JSON.stringify(payload), read_at: read ? '2026-12-01T00:00:00Z' : null, created_at: '2026-12-01T10:00:00Z' }
}

const ITEMS = [
  n('1', 'job_failure', { job_id: 'j1', policy_id: 'p1', policy_name: 'Web server files' }),
  n('2', 'agent_offline', { agent_id: 'a1', agent_name: 'laptop-ana' }),
  n('3', 'job_success', { job_id: 'j2', policy_id: 'p2', policy_name: 'Photo library' }, true),
]

async function mountAt(path: string, items = ITEMS, total = items.length) {
  vi.mocked(api).mockReset()
  vi.mocked(api).mockImplementation(((url: string) => url.startsWith('/api/v1/notifications?')
    ? Promise.resolve({ data: { items, total, unread: 2 } })
    : Promise.resolve(undefined)) as never)
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
  return mountPage(NotificationsPage, { path, pinia })
}

function lastListUrl(): string {
  return vi.mocked(api).mock.calls.map((c) => c[0] as string).filter((u) => u.startsWith('/api/v1/notifications?')).at(-1)!
}

describe('NotificationsPage', () => {
  it('lists the notifications grouped by day', async () => {
    const { wrapper } = await mountAt('/notifications')
    expect(lastListUrl()).toBe('/api/v1/notifications?limit=50&offset=0')
    expect(wrapper.findAll('[data-testid="page-group-section"]')).toHaveLength(1)
    expect(wrapper.findAll('[data-testid^="notification-"][data-unread]')).toHaveLength(2)
  })

  it('filters on the server by unread and by the types of the chosen severity and object', async () => {
    await mountAt('/notifications?view=unread&severity=failing&object=job')
    expect(lastListUrl()).toBe('/api/v1/notifications?limit=50&offset=0&unread=true&type=job_failure')
  })

  it('asks nothing when the filters share no event type', async () => {
    const { wrapper } = await mountAt('/notifications?severity=stale&object=agent')
    expect(api).not.toHaveBeenCalledWith(expect.stringContaining('/api/v1/notifications?'))
    expect(wrapper.find('[data-testid="page-empty"]').text()).toContain('Nothing matches these filters')
  })

  it('groups by severity, failures first', async () => {
    const { wrapper } = await mountAt('/notifications?group=severity')
    const headings = wrapper.findAll('[data-testid="page-group-section"] h2').map((h) => h.text())
    expect(headings[0]).toContain('Failures')
    expect(headings[1]).toContain('Warnings')
    expect(headings[2]).toContain('Resolved and succeeded')
  })

  it('writes a filter into the URL', async () => {
    const { wrapper, router } = await mountAt('/notifications')
    const replace = vi.spyOn(router, 'replace').mockResolvedValue(undefined)
    await wrapper.find('[data-testid="page-severity-failing"]').trigger('click')
    expect(replace).toHaveBeenCalledWith({ query: { severity: 'failing' } })
  })

  it('marks everything read', async () => {
    const { wrapper } = await mountAt('/notifications')
    await wrapper.find('[data-testid="page-mark-all"]').trigger('click')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/notifications/read-all', { method: 'PATCH' })
    expect(wrapper.findAll('[data-unread]')).toHaveLength(0)
  })

  it('offers older notifications when there are more', async () => {
    const { wrapper } = await mountAt('/notifications', ITEMS, 120)
    await wrapper.find('[data-testid="page-load-more"]').trigger('click')
    await flushPromises()
    expect(lastListUrl()).toBe('/api/v1/notifications?limit=50&offset=3')
  })

  it('explains an empty inbox', async () => {
    const { wrapper } = await mountAt('/notifications', [])
    expect(wrapper.find('[data-testid="page-empty"]').text()).toContain('No notifications yet')
  })
})
