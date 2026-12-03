import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage, settle } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Destination, Snapshot, User } from '@/types'
import DestinationDetailPage from './DestinationDetailPage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const destination = {
  id: 'd1',
  name: 'usb-disk',
  type: 'local',
  config: '{"path":"/mnt/usb"}',
  enabled: true,
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
  repo_size_bytes: 1024,
  repo_size_updated_at: '2026-11-01T03:00:00Z',
  repo_initialized_at: '2026-10-01T03:00:00Z',
  retention_enabled: false,
  append_only: false,
  retention_needs_review: false,
  retention_agent_id: '',
  policy_count: 1,
  locks: [],
} as unknown as Destination

const snapshot = {
  id: 's1',
  policy_name: 'web-01 files',
  agent_name: 'web-01',
  hostname: 'web-01',
  restic_snapshot_id: 'abcdef0123456789',
  size_bytes: 2048,
  is_imported: false,
  created_at: '2026-11-30T03:00:00Z',
} as unknown as Snapshot

// mountAs mounts the page for a signed-in user of the given role, with the
// destination the API returns.
async function mountAs(role: 'admin' | 'user', dest: Destination = destination, path = '/destinations/d1') {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.includes('/jobs')) return { data: { items: [], total: 0 } }
    if (url.includes('/snapshots')) return { data: { items: [snapshot], total: 7 } }
    if (url.endsWith('/reset-repository')) return { data: { ...dest, repo_initialized_at: '' } }
    return { data: dest }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  const { wrapper, router } = await mountPage(DestinationDetailPage, {
    pinia, path, stubs: { DestinationSheet: true, RouterLink: true, DestinationRepairSection: true },
  })
  return Object.assign(wrapper, { router })
}

describe('DestinationDetailPage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
  })

  it('lets an admin start a new repository after confirming', async () => {
    const wrapper = await mountAs('admin')

    await wrapper.find('[data-testid="reset-repository"]').trigger('click')
    await settle()
    expect(wrapper.text()).toContain('Start a new repository?')

    await wrapper.find('[data-testid="confirm-reset-repository"]').trigger('click')
    await settle()

    expect(api).toHaveBeenCalledWith(expect.stringMatching(/\/reset-repository$/), { method: 'POST' })
    // The repository is no longer recorded, so the action has nothing left to do.
    expect(wrapper.find('[data-testid="reset-repository"]').exists()).toBe(false)
  })

  it('does not offer it before any backup reached the repository', async () => {
    const wrapper = await mountAs('admin', { ...destination, repo_initialized_at: '' })
    expect(wrapper.find('[data-testid="reset-repository"]').exists()).toBe(false)
  })

  it('does not offer it to the read-only user role', async () => {
    const wrapper = await mountAs('user')
    expect(wrapper.find('[data-testid="reset-repository"]').exists()).toBe(false)
  })

  it('opens on the Overview tab with the health and the snapshot count', async () => {
    const wrapper = await mountAs('admin')
    expect(wrapper.find('[data-testid="overview-summary"]').text()).toContain('Healthy')
    expect(wrapper.find('[data-testid="tab-snapshots"]').text()).toContain('7')
    expect(wrapper.find('[data-testid="tab-overview"]').attributes('data-state')).toBe('active')
  })

  it('opens the tab named in the URL', async () => {
    const wrapper = await mountAs('admin', destination, '/destinations/d1?tab=settings')
    expect(wrapper.find('[data-testid="tab-settings"]').attributes('data-state')).toBe('active')
    expect(wrapper.find('[data-testid="danger-zone"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="overview-summary"]').exists()).toBe(false)
  })

  it('puts the chosen tab in the URL', async () => {
    const wrapper = await mountAs('admin')
    await wrapper.find('[data-testid="tab-retention"]').trigger('mousedown', { button: 0 })
    await settle()
    expect(wrapper.router.currentRoute.value.query.tab).toBe('retention')
    expect(wrapper.find('[data-testid="retention-off"]').exists()).toBe(true)
  })

  it('marks the Integrity tab when the last check failed', async () => {
    const wrapper = await mountAs('admin', { ...destination, last_check_status: 'failed' } as Destination)
    expect(wrapper.find('[data-testid="tab-integrity"] [data-status="failing"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="overview-summary"]').text()).toContain('Check failed')
  })

  it('starts a new repository from the danger zone too', async () => {
    const wrapper = await mountAs('admin', destination, '/destinations/d1?tab=settings')
    await wrapper.find('[data-testid="settings-reset-repository"]').trigger('click')
    await settle()
    expect(wrapper.text()).toContain('Start a new repository?')
  })

  it('shows no danger zone to the read-only user role', async () => {
    const wrapper = await mountAs('user', destination, '/destinations/d1?tab=settings')
    expect(wrapper.find('[data-testid="danger-zone"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="settings-edit"]').exists()).toBe(false)
  })
})
