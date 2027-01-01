import { describe, expect, it, vi } from 'vitest'
import { mountPage } from '@/test/mount'
import { api } from '@/services/api'
import JobDetailPage from './JobDetailPage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))
vi.mock('@/services/websocket', async (importActual) => ({
  ...(await importActual<typeof import('@/services/websocket')>()),
  useWebSocket: vi.fn(),
}))
vi.mock('@/composables/useLiveRefresh', () => ({ useLiveRefresh: vi.fn() }))

// mountJob shows a job with one destination, overridden by dest.
async function mountJob(job: Record<string, unknown>, dest: Record<string, unknown>) {
  const at = '2026-12-27T05:00:00Z'
  vi.mocked(api).mockImplementation(async (url: string) => url.includes('/logs')
    ? { data: [] }
    : {
        data: {
          id: 'j1', policy_name: 'web', agent_name: 'web-01', status: 'succeeded', error: '', params: null,
          created_at: at, started_at: at, ended_at: at, command_sources: [], ...job,
          destinations: [{ id: 'jd1', destination_name: 'nas', status: 'succeeded', size_bytes: 2048, error: '', started_at: at, ended_at: at, ...dest }],
        },
      })
  const { wrapper } = await mountPage(JobDetailPage, { path: '/jobs/j1' })
  return wrapper
}

describe('JobDetailPage', () => {
  it('shows what a restore test restored and each snapshot it could not test', async () => {
    const wrapper = await mountJob(
      { type: 'restore_test', params: { mode: 'restore_verify', max_bytes: 2 ** 30 } },
      {
        error: 'snapshot 1a2b3c4d: no file of /srv/media fits; command source "app-db" (snapshot 5e6f7a8b): dump.sql is larger than the limit',
        restore_test: { status: 'skipped_size', files: 12, bytes: 1536 },
      },
    )
    expect(wrapper.get('[data-testid="job-params"]').text()).toBe('Restore test: Restore and verify, up to 1 GiB per snapshot')
    expect(wrapper.text()).toContain('Tested')
    expect(wrapper.text()).toContain('Partly tested')
    expect(wrapper.text()).toContain('12 files, 1.5 KB')
    expect(wrapper.findAll('td p').map(p => p.text())).toEqual([
      'snapshot 1a2b3c4d: no file of /srv/media fits',
      'command source "app-db" (snapshot 5e6f7a8b): dump.sql is larger than the limit',
    ])
  })

  it('shows the state of a restore test without a result yet', async () => {
    const wrapper = await mountJob({ type: 'restore_test', status: 'pending' }, { status: 'pending' })
    expect(wrapper.find('td [data-status]').text()).toBe('Pending')
    expect(wrapper.text()).not.toContain('2.0 KB')
  })

  it('still shows the size a backup added', async () => {
    const wrapper = await mountJob({ type: 'backup' }, {})
    expect(wrapper.text()).toContain('Added')
    expect(wrapper.text()).toContain('2.0 KB')
  })
})
