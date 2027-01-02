import { describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Policy, User } from '@/types'
import PolicyDetailPage from './PolicyDetailPage.vue'

// The job rows follow live progress on the shared socket: keep it closed.
vi.mock('@/services/websocket', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/websocket')>()),
  wsClient: { subscribe: () => () => {}, onReconnect: () => () => {} },
}))
vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

// mountWithSources mounts the page as a read-only user for a policy with the
// given sources JSON, as the API returns it to that role.
async function mountWithSources(sources: string, path = '/policies/p1', extra: Partial<Policy> = {}, jobs: unknown[] = []) {
  const policy = {
    id: 'p1', name: 'db-backup', agent_id: 'a1', agent_name: 'host', schedule: '0 3 * * *', enabled: true,
    sources, hook_pre_backup: '', hook_post_backup: '', exclude_patterns: '[]', healthcheck_url: '',
    restore_test_mode: 'off',
    destinations: [], created_at: '2026-10-01T00:00:00Z', ...extra,
  } as unknown as Policy
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.includes('/jobs')) return { data: { items: jobs, total: jobs.length } }
    if (url.includes('/snapshots')) return { data: { items: [], total: 3 } }
    return { data: policy }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'user' } as User
  const { wrapper } = await mountPage(PolicyDetailPage, { pinia, path, stubs: { PolicySheet: true, RouterLink: true, PolicySpaceSection: true } })
  return wrapper
}

describe('PolicyDetailPage', () => {
  it('shows the storage section once the policy is loaded', async () => {
    const wrapper = await mountWithSources('[]')
    expect(wrapper.findComponent({ name: 'PolicySpaceSection' }).exists()).toBe(true)
  })

  it('says a command source command is hidden when the server withholds it', async () => {
    const wrapper = await mountWithSources('[{"type":"command","path":"","label":"app-db"},{"type":"directory","path":"/data"}]')
    expect(wrapper.find('[data-testid="command-hidden"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('app-db')
    expect(wrapper.text()).toContain('/data')
  })

  it('opens on the Overview with the snapshot count in the tab bar', async () => {
    const wrapper = await mountWithSources('[]')
    expect(wrapper.find('[data-testid="policy-summary"]').text()).toContain('Never run')
    expect(wrapper.find('[data-testid="tab-snapshots"]').text()).toContain('3')
  })

  it('calls a partial last run partial, not failed', async () => {
    const wrapper = await mountWithSources('[]', '/policies/p1', {}, [{
      id: 'j1', policy_id: 'p1', agent_id: 'a1', type: 'backup', status: 'failed', partial: true,
      destination_results: { total: 2, succeeded: 1, failed: 1 }, created_at: '2026-12-03T10:00:00Z',
    }])
    const summary = wrapper.find('[data-testid="policy-summary"]').text()
    expect(summary).toContain('Last run partly succeeded')
    expect(summary).toContain('1 of 2 destinations failed')
    expect(summary).not.toContain('Last run failed')
    expect(wrapper.find('[data-testid="tab-activity"]').text()).not.toContain('failed')
  })

  it('lists destinations in priority order, linked to their pages', async () => {
    const wrapper = await mountWithSources('[]', '/policies/p1', {
      destinations: [
        { destination_id: 'd2', destination_name: 'Offsite', priority: 2 },
        { destination_id: 'd1', destination_name: 'NAS', priority: 1 },
      ],
    } as Partial<Policy>)
    const links = wrapper.findAllComponents({ name: 'RouterLink' })
      .map((l) => l.props('to') as { name: string; params: { id: string } })
      .filter((to) => to.name === 'destination-detail')
    expect(links.map((to) => to.params.id)).toEqual(['d1', 'd2'])
  })

  it('shows exclude patterns and hook names, never hook commands, on the Settings tab', async () => {
    const wrapper = await mountWithSources('[]', '/policies/p1?tab=settings', {
      exclude_patterns: '["*.tmp",".cache"]',
      hook_pre_backup: '{"name":"stop-db","command":"secret-command","args":[],"timeout_secs":30}',
    })
    expect(wrapper.find('[data-testid="policy-excludes"]').text()).toContain('*.tmp')
    expect(wrapper.text()).toContain('stop-db')
    expect(wrapper.text()).not.toContain('secret-command')
  })

  it('shows the exclude markers, bandwidth limits and overdue alert on the Settings tab', async () => {
    const wrapper = await mountWithSources('[]', '/policies/p1?tab=settings', {
      exclude_if_present: '[".nobackup"]', exclude_caches: true, one_file_system: false,
      limit_upload_kib: 10240, limit_download_kib: 0, stale_after_hours: -1, stale_limit_hours: 48,
    })
    expect(wrapper.find('[data-testid="policy-exclude-markers"]').text()).toContain('.nobackup')
    expect(wrapper.find('[data-testid="policy-upload-limit"]').text()).toContain('10 MiB/s')
    expect(wrapper.text()).toContain('Unlimited')
    expect(wrapper.find('[data-testid="policy-overdue"]').text()).toContain('Automatic, after 48 hours')
  })

  it('shows the restore tests and tells their jobs from the backups', async () => {
    const jobs = [{ id: 'j2', type: 'restore_test', status: 'failed' }, { id: 'j1', type: 'backup', status: 'succeeded' }]
    const overview = await mountWithSources('[]', '/policies/p1', {}, jobs)
    expect(overview.get('[data-testid="restore-test"]').text()).toContain('Restore tests are off')
    // The summary is about the backups, not about the failed test after them.
    expect(overview.get('[data-testid="policy-summary"]').text()).toContain('Last run succeeded')

    const activity = await mountWithSources('[]', '/policies/p1?tab=activity', {}, jobs)
    expect(activity.findAll('tbody tr').map(r => r.get('td').text())).toEqual(['Restore test', 'Backup'])
  })
})
