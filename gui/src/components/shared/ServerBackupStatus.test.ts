import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from '@/test/mount'
import { api } from '@/services/api'
import ServerBackupStatus from './ServerBackupStatus.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

const base = {
  enabled: true, destination_id: 'd', schedule: '30 2 * * *', keep_last: 14,
  last_run_at: '2026-01-01T02:30:00Z', last_status: 'succeeded', last_error: '', last_job_id: 'j',
  last_success_at: '2026-01-01T02:30:00Z', supported: true, driver: 'sqlite', destination_name: 'offsite',
  agent_name: 'a', agent_problem: '', next_run_at: '2026-01-02T02:30:00Z', overdue: false, failing: false,
}

function answer(selfBackup: object | Error, kit: object) {
  vi.mocked(api).mockImplementation(((url: string) => {
    if (url === '/api/v1/settings/self-backup') {
      return selfBackup instanceof Error ? Promise.reject(selfBackup) : Promise.resolve({ data: selfBackup })
    }
    return Promise.resolve({ data: kit })
  }) as never)
}

describe('ServerBackupStatus', () => {
  beforeEach(() => vi.mocked(api).mockReset())

  it('shows the last success and next run when all is well', async () => {
    answer(base, { generated: true, stale: false, generated_at: '2026-01-01T00:00:00Z' })
    const { wrapper } = await mountPage(ServerBackupStatus)
    const text = wrapper.find('[data-testid="server-backup-status"]').text()
    expect(text).toContain('Server backup: last success')
    expect(text).not.toContain('overdue')
    expect(text).not.toContain('recovery kit')
  })

  it.each([
    ['off', { ...base, enabled: false }, { generated: true, stale: false }, 'The server itself is not backed up.'],
    ['without a kit', base, { generated: false, stale: false }, 'No recovery kit has been exported.'],
    ['with a stale kit', base, { generated: true, stale: true }, 'The recovery kit is out of date.'],
  ])('warns when %s', async (_, st, kit, message) => {
    answer(st, kit)
    const { wrapper } = await mountPage(ServerBackupStatus)
    expect(wrapper.find('[data-testid="server-backup-status"]').text()).toContain(message)
  })

  // The fleet health lists a failed or overdue self-backup, with its actions.
  it.each([
    ['overdue', { ...base, overdue: true }],
    ['failed', { ...base, last_status: 'failed' }],
  ])('leaves a self-backup that is %s to the attention list', async (_, st) => {
    answer(st, { generated: true, stale: false })
    const { wrapper } = await mountPage(ServerBackupStatus)
    const text = wrapper.find('[data-testid="server-backup-status"]').text()
    expect(text).not.toContain('overdue')
    expect(text).not.toContain('failed')
  })

  it('hides itself when the status cannot be read', async () => {
    answer(new Error('forbidden'), { generated: false, stale: false })
    const { wrapper } = await mountPage(ServerBackupStatus)
    expect(wrapper.find('[data-testid="server-backup-status"]').exists()).toBe(false)
  })
})
