import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Policy, PolicyDestination, User } from '@/types'
import RestoreTestSection from './RestoreTestSection.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

function destination(name: string, last: Partial<PolicyDestination> = {}): PolicyDestination {
  return {
    destination_id: name, destination_name: name, priority: 1, last_restore_test_at: null,
    last_restore_test_status: '', last_restore_test_job_id: '', last_restore_test_passed_at: null, ...last,
  }
}

// What GET /jobs/{id} answers for the last tests.
const jobs: Record<string, unknown> = {
  'job-size': {
    error: 'snapshot 1a2b3c4d: no file of /srv/media fits; command source "app-db" (snapshot 5e6f7a8b): dump.sql is larger than the limit',
    restore_test: { status: 'skipped_size', files: 12, bytes: 1536 },
  },
}

async function mountSection(policy: Partial<Policy>, role: 'admin' | 'user' = 'admin') {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  const { wrapper } = await mountPage(RestoreTestSection, {
    pinia,
    props: {
      policy: {
        id: 'p1', restore_test_mode: 'restore', restore_test_schedule: '0 5 * * 0', restore_test_max_bytes: 2 ** 30,
        restore_test_overdue: false, last_restore_test_passed_at: null, destinations: [], ...policy,
      },
    },
    stubs: { RouterLink: true },
  })
  return wrapper
}

const runButton = '[data-testid="run-restore-test"]'

describe('RestoreTestSection', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset().mockImplementation(async (url: string) => {
      const job = jobs[url.replace('/api/v1/jobs/', '')]
      if (!job) throw new Error('not found')
      return { data: { destinations: [job] } }
    })
  })

  it('shows the last result of each destination, and why it did not pass', async () => {
    const at = '2026-12-27T05:00:00Z'
    const wrapper = await mountSection({
      destinations: [
        destination('nas', { last_restore_test_at: at, last_restore_test_status: 'passed', last_restore_test_job_id: 'gone', last_restore_test_passed_at: at }),
        destination('s3', { last_restore_test_at: at, last_restore_test_status: 'skipped_size', last_restore_test_job_id: 'job-size', last_restore_test_passed_at: '2026-12-01T05:00:00Z' }),
        destination('b2', { last_restore_test_at: at, last_restore_test_status: 'skipped_disk' }),
        destination('sftp', { last_restore_test_at: at, last_restore_test_status: 'failed' }),
        destination('new'),
      ],
    })
    expect(wrapper.text()).toContain('up to 1 GiB per snapshot')

    const rows = wrapper.findAll('[data-testid="restore-test-destination"]')
    expect(rows.map(r => r.get('[data-status]').text()))
      .toEqual(['Passed', 'Partly tested', 'Not enough disk space', 'Failed', 'Never tested'])
    expect(rows[0]!.text()).not.toContain('Last passed')
    expect(rows[1]!.text()).toContain('12 files, 1.5 KB')
    expect(rows[1]!.findAll('p').map(p => p.text())).toEqual([
      'snapshot 1a2b3c4d: no file of /srv/media fits',
      'command source "app-db" (snapshot 5e6f7a8b): dump.sql is larger than the limit',
      expect.stringContaining('Last passed Dec 1, 2026'),
    ])
    expect(rows[3]!.text()).toContain('Never passed yet')
    expect(rows[4]!.text()).not.toContain('Never passed yet')
  })

  it('says since when an overdue policy was not tested', async () => {
    const wrapper = await mountSection({ restore_test_overdue: true, last_restore_test_passed_at: '2026-11-01T12:00:00Z' })
    expect(wrapper.get('[data-testid="restore-test-overdue"]').text()).toContain('Not tested since Nov 1, 2026')
  })

  it('offers no run while the tests are off, nor to a viewer', async () => {
    const off = await mountSection({ restore_test_mode: 'off' })
    expect(off.text()).toContain('Restore tests are off')
    expect(off.find(runButton).exists()).toBe(false)

    const viewer = await mountSection({}, 'user')
    expect(viewer.find(runButton).exists()).toBe(false)
  })

  it('runs the tests and says why a destination got none', async () => {
    const wrapper = await mountSection({})
    vi.mocked(api).mockResolvedValueOnce({
      data: {
        jobs: [{ destination_id: 'd1', destination_name: 'nas', job_id: 'j1' }],
        skipped: [{ destination_id: 'd2', destination_name: 's3', reason: 'a restore test is already queued or running' }],
      },
    })
    await wrapper.get(runButton).trigger('click')
    await flushPromises()

    expect(api).toHaveBeenCalledWith('/api/v1/policies/p1/trigger-restore-test', { method: 'POST' })
    expect(wrapper.emitted('triggered')).toHaveLength(1)
    const result = wrapper.get('[data-testid="restore-test-run"]').text()
    expect(result).toContain('nas: restore test started.')
    expect(result).toContain('s3: not started, a restore test is already queued or running.')
  })

  it('shows the reason when nothing could be started', async () => {
    const wrapper = await mountSection({})
    vi.mocked(api).mockRejectedValueOnce({ data: { error: { message: 'nas: the agent is offline' } } })
    await wrapper.get(runButton).trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('nas: the agent is offline')
    expect(wrapper.emitted('triggered')).toBeUndefined()
  })
})
