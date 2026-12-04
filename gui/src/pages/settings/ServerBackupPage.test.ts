import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import type { RecoveryKitStatus, SelfBackupStatus } from '@/types'
import ServerBackupPage from './ServerBackupPage.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

const DEST_ID = '0190a000-0000-7000-8000-000000000001'
const PASSPHRASE = 'correct horse battery staple'

function selfBackup(over: Partial<SelfBackupStatus> = {}): SelfBackupStatus {
  return {
    enabled: true,
    destination_id: DEST_ID,
    schedule: '30 2 * * *',
    keep_last: 14,
    stream_timeout_minutes: 240,
    last_run_at: null,
    last_status: '',
    last_error: '',
    last_job_id: '',
    last_success_at: null,
    failing: false,
    supported: true,
    driver: 'sqlite',
    destination_name: 'offsite',
    agent_name: 'backup-agent',
    agent_problem: '',
    next_run_at: '2026-01-02T02:30:00Z',
    overdue: false,
    archive_public_key: 'age1testpublickeynotreal',
    archive_keys: 1,
    max_archive_keys: 10,
    keys: [{ fingerprint: '1111111111111111', public_key: 'age1testpublickeynotreal', created_at: '2026-01-01T00:00:00Z', current: true, tag: 'arkeep:server-key:1111111111111111' }],
    ...over,
  }
}

type Opts = { method?: string; body?: unknown }

// openPage mounts the page; kitResult answers the export POST, retireResult
// the retire-key POST. kit may be a function, called at each status fetch.
async function openPage(st: SelfBackupStatus = selfBackup(), kit: RecoveryKitStatus | (() => RecoveryKitStatus) = { generated: false, stale: false, second_factor_required: false },
  kitResult: () => Promise<unknown> = () => Promise.resolve('kit file'),
  retireResult: () => Promise<unknown> = () => Promise.resolve({ data: { keys: 1 } })) {
  vi.mocked(api).mockImplementation(((url: string, opts?: Opts) => {
    if (url.startsWith('/api/v1/destinations')) {
      return Promise.resolve({ data: { items: [{ id: DEST_ID, name: 'offsite' }], total: 1 } })
    }
    if (url === '/api/v1/settings/recovery-kit') {
      return opts?.method === 'POST' ? kitResult() : Promise.resolve({ data: typeof kit === 'function' ? kit() : kit })
    }
    if (url === '/api/v1/settings/self-backup/retire-key') return retireResult()
    if (url === '/api/v1/settings/self-backup') {
      return Promise.resolve({ data: opts?.method === 'PUT' ? { ...st, ...(opts.body as object) } : st })
    }
    return Promise.resolve({ data: {} })
  }) as never)
  const { wrapper } = await mountPage(ServerBackupPage)
  return wrapper
}

function call(method: string, url: string) {
  return vi.mocked(api).mock.calls.find(([u, o]) => u === url && (o as Opts | undefined)?.method === method)
}

describe('ServerBackupPage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
    URL.createObjectURL = vi.fn(() => 'blob:kit')
    URL.revokeObjectURL = vi.fn()
  })

  it('shows the status and an overdue badge', async () => {
    const wrapper = await openPage(selfBackup({ overdue: true, last_status: 'failed', failing: true, last_error: 'agent offline', last_run_at: '2026-01-01T02:30:00Z' }))
    const status = wrapper.find('[data-testid="self-backup-status"]').text()
    expect(status).toContain('Overdue')
    expect(status).toContain('agent offline')
    expect(status).toContain('backup-agent')
  })

  it('says when the database cannot be dumped', async () => {
    const wrapper = await openPage(selfBackup({ supported: false, unsupported_reason: 'pg_dump is not installed' }))
    expect(wrapper.find('[data-testid="unsupported"]').text()).toContain('pg_dump is not installed')
  })

  it('saves the settings', async () => {
    const wrapper = await openPage()
    await wrapper.find('#self-backup-keep-last').setValue('30')
    await submitForm(wrapper)
    expect(call('PUT', '/api/v1/settings/self-backup')?.[1]?.body).toEqual({
      enabled: true, destination_id: DEST_ID, schedule: '30 2 * * *', keep_last: 30, stream_timeout_minutes: 240,
    })
  })

  it('refuses keep_last out of range and an empty schedule', async () => {
    const wrapper = await openPage()
    await wrapper.find('#self-backup-keep-last').setValue('0')
    await wrapper.find('#self-backup-schedule').setValue('')
    await submitForm(wrapper)
    expect(wrapper.text()).toContain('Must be a whole number between 1 and 365')
    expect(wrapper.text()).toContain('A schedule is required')
    expect(call('PUT', '/api/v1/settings/self-backup')).toBeUndefined()
  })

  it('warns when no kit was exported, and when the kit is stale', async () => {
    let wrapper = await openPage()
    expect(wrapper.find('[data-testid="kit-never"]').exists()).toBe(true)
    wrapper.unmount()
    wrapper = await openPage(selfBackup(), { generated: true, generated_at: '2026-01-01T00:00:00Z', generated_by: 'admin@example.com', stale: true, second_factor_required: false })
    expect(wrapper.find('[data-testid="kit-generated"]').text()).toContain('admin@example.com')
    expect(wrapper.find('[data-testid="kit-stale"]').exists()).toBe(true)
  })

  it.each([
    ['too short', 'short one', 'At least 16 characters'],
    ['too repetitive', 'abababababababababab', 'At least 8 different characters'],
  ])('keeps export disabled for a passphrase %s', async (_, passphrase, message) => {
    const wrapper = await openPage()
    await wrapper.find('#kit-current-password').setValue('my password')
    await wrapper.find('#kit-passphrase').setValue(passphrase)
    await wrapper.find('#kit-passphrase-confirm').setValue(passphrase)
    expect(wrapper.text()).toContain(message)
    expect(wrapper.find('[data-testid="recovery-kit"] button[type="submit"]').attributes('disabled')).toBeDefined()
  })

  it('exports the kit, then forgets what was typed', async () => {
    const wrapper = await openPage()
    await wrapper.find('#kit-current-password').setValue('my password')
    await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
    await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
    await wrapper.find('[data-testid="recovery-kit"] form').trigger('submit')
    await flushPromises()

    const post = call('POST', '/api/v1/settings/recovery-kit')
    expect(post?.[1]?.body).toEqual({ current_password: 'my password', passphrase: PASSPHRASE })
    expect(URL.createObjectURL).toHaveBeenCalled()
    expect(wrapper.find('#kit-totp').exists()).toBe(false)
    expect((wrapper.find('#kit-passphrase').element as HTMLInputElement).value).toBe('')
    expect((wrapper.find('#kit-current-password').element as HTMLInputElement).value).toBe('')
  })

  it('shows the server message when the export is refused', async () => {
    const wrapper = await openPage(selfBackup(), { generated: false, stale: false, second_factor_required: false },
      () => Promise.reject({ data: JSON.stringify({ error: { message: 'current password is incorrect', code: 'bad_request' } }) }))
    await wrapper.find('#kit-current-password').setValue('wrong')
    await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
    await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
    await wrapper.find('[data-testid="recovery-kit"] form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-testid="kit-error"]').text()).toBe('current password is incorrect')
    expect(URL.createObjectURL).not.toHaveBeenCalled()
  })

  it('revokes the download URL only after the browser had time to start the download', async () => {
    const wrapper = await openPage()
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    try {
      await wrapper.find('#kit-current-password').setValue('my password')
      await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
      await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
      await wrapper.find('[data-testid="recovery-kit"] form').trigger('submit')
      await flushPromises()
      expect(URL.createObjectURL).toHaveBeenCalled()
      expect(URL.revokeObjectURL).not.toHaveBeenCalled()
      vi.runAllTimers()
      expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:kit')
    } finally {
      vi.useRealTimers()
    }
  })

  it('asks for the authentication code when the account has two-factor', async () => {
    const wrapper = await openPage(selfBackup(), { generated: false, stale: false, second_factor_required: true })
    await wrapper.find('#kit-current-password').setValue('my password')
    await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
    await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
    const submit = () => wrapper.find('[data-testid="recovery-kit"] button[type="submit"]')
    expect(submit().attributes('disabled')).toBeDefined()
    await wrapper.find('#kit-totp').setValue('12345')
    expect(submit().attributes('disabled')).toBeDefined()
    await wrapper.find('#kit-totp').setValue('123456')
    expect(submit().attributes('disabled')).toBeUndefined()
    await wrapper.find('[data-testid="recovery-kit"] form').trigger('submit')
    await flushPromises()
    expect(call('POST', '/api/v1/settings/recovery-kit')?.[1]?.body).toEqual({
      current_password: 'my password', totp_code: '123456', passphrase: PASSPHRASE,
    })
    expect((wrapper.find('#kit-totp').element as HTMLInputElement).value).toBe('')
  })

  it('shows the archive key and rotates it after confirmation', async () => {
    const wrapper = await openPage()
    expect(wrapper.find('[data-testid="archive-public-key"]').text()).toBe('age1testpublickeynotreal')
    window.confirm = vi.fn(() => false)
    await wrapper.find('[data-testid="rotate-key"]').trigger('click')
    await flushPromises()
    expect(call('POST', '/api/v1/settings/self-backup/rotate-key')).toBeUndefined()
    window.confirm = vi.fn(() => true)
    await wrapper.find('[data-testid="rotate-key"]').trigger('click')
    await flushPromises()
    expect(call('POST', '/api/v1/settings/self-backup/rotate-key')).toBeDefined()
    expect(wrapper.find('[data-testid="archive-key"]').text()).toContain('Export a new recovery kit now')
  })

  it('says no archive key exists before the self-backup is enabled', async () => {
    const wrapper = await openPage(selfBackup({ enabled: false, archive_keys: 0, archive_public_key: '' }))
    expect(wrapper.find('[data-testid="rotate-key"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="archive-key"]').text()).toContain('No archive key yet')
  })

  it('saves the stream time limit and refuses one out of range', async () => {
    const wrapper = await openPage()
    await wrapper.find('#self-backup-stream-timeout').setValue('5')
    await submitForm(wrapper)
    expect(wrapper.text()).toContain('Must be a whole number between 10 and 1440')
    expect(call('PUT', '/api/v1/settings/self-backup')).toBeUndefined()
    await wrapper.find('#self-backup-stream-timeout').setValue('600')
    await submitForm(wrapper)
    expect((call('PUT', '/api/v1/settings/self-backup')?.[1]?.body as { stream_timeout_minutes: number }).stream_timeout_minutes).toBe(600)
  })

  it('reloads the kit status when the export is refused for the second factor', async () => {
    // Two-factor was turned on elsewhere after the page loaded: the first
    // status asks for no code, the server then refuses without one.
    let fetches = 0
    const wrapper = await openPage(selfBackup(),
      () => ({ generated: false, stale: false, second_factor_required: fetches++ > 0 }),
      () => Promise.reject({ data: JSON.stringify({ error: { message: 'authentication code is missing, incorrect or already used: wait for the next one', code: 'second_factor_required' } }) }))
    expect(wrapper.find('#kit-totp').exists()).toBe(false)
    await wrapper.find('#kit-current-password').setValue('my password')
    await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
    await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
    await wrapper.find('[data-testid="recovery-kit"] form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-testid="kit-error"]').text()).toContain('authentication code')
    expect(wrapper.find('#kit-totp').exists()).toBe(true)
  })

  it('says until when the export is held after two-factor was turned off', async () => {
    const wrapper = await openPage(selfBackup(), { generated: false, stale: false, second_factor_required: false, export_blocked_until: '2026-01-02T03:04:05Z' })
    expect(wrapper.find('[data-testid="kit-blocked"]').text()).toContain('can be exported again from')
    await wrapper.find('#kit-current-password').setValue('my password')
    await wrapper.find('#kit-passphrase').setValue(PASSPHRASE)
    await wrapper.find('#kit-passphrase-confirm').setValue(PASSPHRASE)
    expect(wrapper.find('[data-testid="recovery-kit"] button[type="submit"]').attributes('disabled')).toBeDefined()
  })

  it('lists the archive keys and retires an older one, showing why the server refuses', async () => {
    const keys = [
      { fingerprint: 'aaaaaaaaaaaaaaaa', public_key: 'age1old', created_at: '2026-01-01T00:00:00Z', current: false, tag: 'arkeep:server-key:aaaaaaaaaaaaaaaa' },
      { fingerprint: 'bbbbbbbbbbbbbbbb', public_key: 'age1new', created_at: '2026-02-01T00:00:00Z', current: true, tag: 'arkeep:server-key:bbbbbbbbbbbbbbbb' },
    ]
    const wrapper = await openPage(selfBackup({ archive_keys: 2, keys }), undefined, undefined,
      () => Promise.reject({ data: { error: { message: 'the archive key is still needed: run restic forget --tag arkeep:server-key:aaaaaaaaaaaaaaaa --prune there first', code: 'conflict' } } }))
    expect(wrapper.find('[data-testid="archive-keys"]').text()).toContain('aaaaaaaaaaaaaaaa')
    expect(wrapper.find('[data-testid="retire-bbbbbbbbbbbbbbbb"]').exists()).toBe(false)
    window.confirm = vi.fn(() => true)
    await wrapper.find('[data-testid="retire-aaaaaaaaaaaaaaaa"]').trigger('click')
    await flushPromises()
    expect(call('POST', '/api/v1/settings/self-backup/retire-key')?.[1]?.body).toEqual({ fingerprint: 'aaaaaaaaaaaaaaaa', force: false })
    expect(wrapper.find('[data-testid="retire-error"]').text()).toContain('restic forget --tag arkeep:server-key:aaaaaaaaaaaaaaaa')
    expect(wrapper.find('[data-testid="retire-force"]').exists()).toBe(false)
  })

  it('disables rotation at the key cap', async () => {
    const wrapper = await openPage(selfBackup({ archive_keys: 10 }))
    expect(wrapper.find('[data-testid="rotate-key"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="key-cap"]').text()).toContain('At most 10 keys')
  })
})
