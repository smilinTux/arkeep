import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage, openMenu, settle } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Destination, Job, Snapshot, User } from '@/types'
import JobRunList from '@/components/shared/JobRunList.vue'
import { useToast } from '@/composables/useToast'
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
async function mountAs(role: 'admin' | 'user', dest: Destination = destination, path = '/destinations/d1', checkJobs: Job[] = []) {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.includes('/jobs') && url.includes('type=check')) return { data: { items: checkJobs, total: checkJobs.length } }
    if (url.includes('/jobs')) return { data: { items: [], total: 0 } }
    if (url.includes('/snapshots')) return { data: { items: [snapshot], total: 7 } }
    if (url.endsWith('/reset-repository')) return { data: { ...dest, repo_initialized_at: '' } }
    if (url.endsWith('/external-removal/acknowledge')) return { data: { ...dest, external_removal_at: '' } }
    return { data: dest }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  const { wrapper, router } = await mountPage(DestinationDetailPage, {
    pinia, path, stubs: { DestinationSheet: true, RouterLink: true, DestinationRepairSection: true, DestinationSpaceSection: true },
  })
  return Object.assign(wrapper, { router })
}

describe('DestinationDetailPage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
    useToast().toasts.value = []
  })

  // Retention and checks need a retention policy and an agent to run them.
  const retaining: Destination = { ...destination, retention_enabled: true, retention_agent_id: 'a1', retention_schedule: '0 3 * * *' }

  it('toasts when retention starts, with a link to its job', async () => {
    const wrapper = await mountAs('admin', retaining)
    vi.mocked(api).mockImplementation(async (url: string) =>
      url.endsWith('/trigger-retention') ? { data: { job_id: 'j9' } } : { data: { items: [], total: 0 } })
    await wrapper.get('[data-testid="run-retention"]').trigger('click')
    await settle()
    const [toast] = useToast().toasts.value
    expect(toast).toMatchObject({ variant: 'success', title: 'Retention started on usb-disk' })
    expect(toast!.action!.to).toEqual({ name: 'job-detail', params: { id: 'j9' } })
  })

  it('toasts why an action failed, in plain words', async () => {
    const wrapper = await mountAs('admin', retaining)
    vi.mocked(api).mockRejectedValue(Object.assign(new Error(''), { status: 403 }))
    await wrapper.get('[data-testid="run-check"]').trigger('click')
    await settle()
    const [toast] = useToast().toasts.value
    expect(toast).toMatchObject({ variant: 'destructive', description: 'You do not have permission to do this. Ask an administrator if you need it.' })
  })

  it('shows the storage section once the destination is loaded', async () => {
    const wrapper = await mountAs('user')
    expect(wrapper.findComponent({ name: 'DestinationSpaceSection' }).exists()).toBe(true)
  })

  it('lets an admin start a new repository after confirming', async () => {
    const wrapper = await mountAs('admin')

    // Starting a new repository is in the header's overflow menu.
    await openMenu(wrapper, '[data-testid="page-actions-menu"]')
    await wrapper.get('[data-testid="reset-repository-item"]').trigger('click')
    await settle()
    expect(wrapper.text()).toContain('Start a new repository?')

    await wrapper.find('[data-testid="confirm-reset-repository"]').trigger('click')
    await settle()

    expect(api).toHaveBeenCalledWith(expect.stringMatching(/\/reset-repository$/), { method: 'POST' })
    // The repository is no longer recorded, so the action has nothing left to do.
    await openMenu(wrapper, '[data-testid="page-actions-menu"]')
    expect(wrapper.find('[data-testid="reset-repository-item"]').exists()).toBe(false)
  })

  it('does not offer it before any backup reached the repository', async () => {
    const wrapper = await mountAs('admin', { ...destination, repo_initialized_at: '' })
    await openMenu(wrapper, '[data-testid="page-actions-menu"]')
    expect(wrapper.find('[data-testid="delete-item"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="reset-repository-item"]').exists()).toBe(false)
  })

  it('shows a maintenance still waiting for running jobs as entering in its header', async () => {
    const wrapper = await mountAs('user', {
      ...destination,
      maintenance: { since: '2026-11-21T10:00:00Z', by: 'jane@example.com', repair_job_id: '', effective: false },
    } as Destination)
    const badges = wrapper.findAll('[data-testid="maintenance-badge"]')
    expect(badges.length).toBeGreaterThan(0)
    for (const b of badges) expect(b.text()).toBe('Entering maintenance')
  })

  it('does not offer it to the read-only user role', async () => {
    const wrapper = await mountAs('user')
    // No action of the page is open to the read-only role: no menu at all.
    expect(wrapper.find('[data-testid="page-actions-menu"]').exists()).toBe(false)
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

  describe('delete rights, on the Settings tab', () => {
    const SETTINGS = '/destinations/d1?tab=settings'
    const s3 = { ...destination, type: 's3', config: '{"bucket":"b","endpoint":"s3.example.com"}' } as Destination

    it('warns when every backup host receives the only credentials', async () => {
      const wrapper = await mountAs('user', { ...s3, has_maintenance_credentials: false }, SETTINGS)
      expect(wrapper.find('[data-testid="delete-rights-shared"]').exists()).toBe(true)
    })

    it('names the maintenance agent when it alone has the maintenance credentials', async () => {
      const wrapper = await mountAs('user', { ...s3, has_maintenance_credentials: true, retention_agent_name: 'vault-host' }, SETTINGS)
      const section = wrapper.find('[data-testid="delete-rights"]')
      expect(section.text()).toContain('Only vault-host, the maintenance agent, receives the maintenance credentials.')
      expect(wrapper.find('[data-testid="delete-rights-shared"]').exists()).toBe(false)
    })

    it('says nobody deletes from an append-only destination', async () => {
      const wrapper = await mountAs('user', { ...s3, append_only: true }, SETTINGS)
      expect(wrapper.find('[data-testid="delete-rights"]').text()).toContain('Arkeep never deletes snapshots')
    })

    it('leaves it to the storage for a local destination', async () => {
      const wrapper = await mountAs('user', destination, SETTINGS)
      expect(wrapper.find('[data-testid="delete-rights"]').text()).toContain('the storage itself decides who can delete')
      expect(wrapper.find('[data-testid="delete-rights-shared"]').exists()).toBe(false)
    })
  })

  it('shows the rolling check cycle, when all data was last read, and the recent checks', async () => {
    const rolling = {
      ...destination, check_enabled: true, check_schedule: '0 3 * * *', check_mode: 'rolling', check_rolling_parts: 30, check_rolling_next: 4,
      last_full_coverage_at: '2026-11-20T03:00:00Z',
    } as unknown as Destination
    const check = {
      id: 'j1', type: 'check', status: 'succeeded', error: '', created_at: '2026-12-01T03:00:00Z',
      started_at: '2026-12-01T03:00:00Z', ended_at: '2026-12-01T03:02:05Z',
      params: { mode: 'rolling', part: 3, parts: 30 },
    } as unknown as Job
    const wrapper = await mountAs('user', rolling, '/destinations/d1?tab=integrity', [check])

    expect(wrapper.text()).toContain('All data over 30 runs (part 4 next)')
    expect(wrapper.find('[data-testid="full-coverage"]').text()).not.toContain('Not yet')
    // The rows are links (stubbed here): the history labels each run with what it read.
    const history = wrapper.find('[data-testid="check-history"]').findComponent(JobRunList)
    expect(history.props('jobs')).toEqual([check])
    expect(history.props('detail')!(check)).toBe('Part 3 of 30 of the data')
    expect(vi.mocked(api).mock.calls.some(([url]) => String(url).includes('&type=check&limit=5'))).toBe(true)
  })

  it('says when a rolling cycle has not completed yet', async () => {
    const rolling = { ...destination, check_enabled: true, check_schedule: '0 3 * * *', check_mode: 'rolling', check_rolling_parts: 30, check_rolling_next: 1, last_full_coverage_at: '' } as unknown as Destination
    const wrapper = await mountAs('user', rolling, '/destinations/d1?tab=integrity')
    expect(wrapper.find('[data-testid="full-coverage"]').text()).toContain('Not yet')
    expect(wrapper.find('[data-testid="check-history"]').text()).toContain('No integrity check has run yet.')
  })

  describe('snapshots removed outside Arkeep', () => {
    const alerted = { ...destination, external_removal_at: '2026-12-01T03:00:00Z' } as Destination
    const alertedWithRetention = { ...alerted, retention_enabled: true, retention_schedule: '0 4 * * *', retention_daily: 7 } as Destination
    const held = 'Retention on this destination is held until you acknowledge this.'

    it('shows the alert and lets an admin acknowledge it', async () => {
      const wrapper = await mountAs('admin', alertedWithRetention)
      expect(wrapper.find('[data-testid="external-removal-alert"]').exists()).toBe(true)
      expect(wrapper.text()).toContain(held)

      await wrapper.find('[data-testid="acknowledge-external-removal"]').trigger('click')
      await settle()

      expect(api).toHaveBeenCalledWith(expect.stringMatching(/\/external-removal\/acknowledge$/), { method: 'POST' })
      expect(wrapper.find('[data-testid="external-removal-alert"]').exists()).toBe(false)
    })

    it('shows the alert without the action to the read-only user role', async () => {
      const wrapper = await mountAs('user', alerted)
      expect(wrapper.find('[data-testid="external-removal-alert"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="acknowledge-external-removal"]').exists()).toBe(false)
    })

    it('does not claim a hold on a destination without retention', async () => {
      const wrapper = await mountAs('admin', alerted)
      expect(wrapper.find('[data-testid="external-removal-alert"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="external-removal-held"]').exists()).toBe(false)
      expect(wrapper.text()).not.toContain(held)
    })

    it('does not claim a hold on an append-only destination', async () => {
      const wrapper = await mountAs('admin', { ...alertedWithRetention, append_only: true } as Destination)
      expect(wrapper.find('[data-testid="external-removal-held"]').exists()).toBe(false)
    })

    it('shows nothing without an alert', async () => {
      const wrapper = await mountAs('admin')
      expect(wrapper.find('[data-testid="external-removal-alert"]').exists()).toBe(false)
    })

    it('marks the Snapshots tab and the health', async () => {
      const wrapper = await mountAs('user', alerted)
      expect(wrapper.find('[data-testid="tab-snapshots"] [data-status="failing"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="overview-summary"]').text()).toContain('Snapshots removed outside Arkeep')
    })
  })
})
