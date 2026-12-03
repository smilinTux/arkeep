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
})
