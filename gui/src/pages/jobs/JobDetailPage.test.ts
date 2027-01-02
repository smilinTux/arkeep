import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Job, JobLog, User } from '@/types'
import JobDetailPage from './JobDetailPage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

vi.mock('vue-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRoute: () => ({ params: { id: 'j1' }, query: {} }),
}))

// No live updates in these tests: the job is finished.
vi.mock('@/services/websocket', async () => {
  const { ref } = await import('vue')
  return {
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    liveUpdatesUnavailable: ref(false),
    useWebSocket: () => {},
    wsClient: { subscribe: () => () => {}, onReconnect: () => () => {} },
  }
})

const DEST_ID = '3f2a9c1e-0b7d-4e21-9a55-6c1d2e3f4a5b'
const RESTIC = 'Fatal: unable to open config file: Stat: stat /mnt/usb/config: no such file or directory\nIs there a repository at the following location?'

const job = {
  id: 'j1',
  policy_id: 'p1',
  policy_name: 'web-01 nightly',
  agent_id: 'a1',
  agent_name: 'web-01',
  type: 'backup',
  status: 'failed',
  error: `backup to destination ${DEST_ID} failed: ${RESTIC}`,
  started_at: '2026-11-01T03:00:00Z',
  ended_at: '2026-11-01T03:01:00Z',
  created_at: '2026-11-01T03:00:00Z',
  destinations: [{
    id: 'jd1', destination_id: DEST_ID, destination_name: 'usb-disk', status: 'failed',
    snapshot_id: '', size_bytes: 0, started_at: '2026-11-01T03:00:00Z', ended_at: '2026-11-01T03:01:00Z', error: RESTIC,
  }],
} as Job

const logs: JobLog[] = [
  { id: 'l1', level: 'info', message: `backing up to destination ${DEST_ID} (type: local)`, timestamp: '2026-11-01T03:00:00Z' },
]

async function mountJob() {
  // String(): the test runner also calls the mock once without a URL.
  vi.mocked(api).mockImplementation(async (url: string) => (String(url).endsWith('/logs') ? { data: logs } : { data: job }))
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
  const { wrapper } = await mountPage(JobDetailPage, { pinia, stubs: { RouterLink: true } })
  return wrapper
}

// mountTestJob shows a job with one destination, overridden by dest.
async function mountTestJob(fields: Record<string, unknown>, dest: Record<string, unknown>) {
  const at = '2026-12-27T05:00:00Z'
  vi.mocked(api).mockImplementation(async (url: string) => String(url).includes('/logs')
    ? { data: [] }
    : {
        data: {
          id: 'j1', policy_name: 'web', agent_name: 'web-01', status: 'succeeded', error: '', params: null,
          created_at: at, started_at: at, ended_at: at, command_sources: [], ...fields,
          destinations: [{ id: 'jd1', destination_name: 'nas', status: 'succeeded', size_bytes: 2048, error: '', started_at: at, ended_at: at, ...dest }],
        },
      })
  const { wrapper } = await mountPage(JobDetailPage, { path: '/jobs/j1' })
  return wrapper
}

describe('JobDetailPage', () => {
  beforeEach(() => vi.mocked(api).mockReset())

  it('names destinations in the log instead of their IDs', async () => {
    const text = (await mountJob()).text()
    expect(text).toContain('backing up to destination usb-disk (type: local)')
    expect(text).not.toContain(DEST_ID)
  })

  it('explains a known failure and keeps the raw text as details', async () => {
    const wrapper = await mountJob()
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain('No repository was found at this location.')
    expect(alert.get('[data-testid="error-details"]').text()).toContain('backup to destination usb-disk failed')
  })

  it('shows what a restore test restored and each snapshot it could not test', async () => {
    const wrapper = await mountTestJob(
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
    expect(wrapper.findAll('[data-testid="restore-test-problem"]').map(p => p.text())).toEqual([
      'snapshot 1a2b3c4d: no file of /srv/media fits',
      'command source "app-db" (snapshot 5e6f7a8b): dump.sql is larger than the limit',
    ])
  })

  it('shows the state of a restore test without a result yet', async () => {
    const wrapper = await mountTestJob({ type: 'restore_test', status: 'cancelled' }, { status: 'cancelled' })
    expect(wrapper.find('tbody [data-status]').text()).toBe('Cancelled')
    expect(wrapper.text()).not.toContain('2 KB')
  })

  it('still shows the size a backup added', async () => {
    const wrapper = await mountTestJob({ type: 'backup' }, {})
    expect(wrapper.text()).toContain('Added')
    expect(wrapper.text()).toContain('2 KB')
  })
})
