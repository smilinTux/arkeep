import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { Policy, User } from '@/types'
import PolicySheet from './PolicySheet.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

// The API serves one enabled destination; every other call succeeds empty.
function mockApi() {
  vi.mocked(api).mockReset().mockImplementation(async (url: string) => {
    if (url.startsWith('/api/v1/destinations?')) {
      return { data: { items: [{ id: 'd1', name: 'Dest 1', type: 'local', enabled: true }], total: 1 } }
    }
    return { data: {} }
  })
}

// openCreate mounts the sheet for a new policy, with the agent combobox
// (which loads agents from the API) stubbed.
async function openCreate() {
  const { wrapper } = await mountPage(PolicySheet, {
    props: { open: true, policy: null },
    stubs: { AsyncCombobox: true },
  })
  return wrapper
}

// createCall returns the body of the policy creation request, if any.
function createBody() {
  const call = vi.mocked(api).mock.calls.find(([url, opts]) => url === '/api/v1/policies' && opts?.method === 'POST')
  return call?.[1]?.body as Record<string, unknown> | undefined
}

// openExclusions unfolds the exclusions of the Sources section and waits
// until their fields are rendered.
async function openExclusions(wrapper: Awaited<ReturnType<typeof openCreate>>) {
  await wrapper.findAll('button').find((b) => b.text().startsWith('Exclusions'))!.trigger('click')
  await vi.waitFor(() => {
    if (!wrapper.find('#exclude-if-present').exists()) throw new Error('the exclusions are not rendered yet')
  })
}

// openAdvanced unfolds the Advanced section.
async function openAdvanced(wrapper: Awaited<ReturnType<typeof openCreate>>) {
  await wrapper.find('#policy-section-advanced button[aria-expanded]').trigger('click')
  await vi.waitFor(() => {
    if (!wrapper.find('#limit-upload').exists()) throw new Error('the advanced options are not rendered yet')
  })
}

// fillValid fills every required field of a new policy.
async function fillValid(wrapper: Awaited<ReturnType<typeof openCreate>>) {
  await wrapper.find('#policy-name').setValue('Nightly')
  wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'a1')
  await wrapper.find('#source-path-0').setValue('/var/lib/data')
  const dest = wrapper.findAll('div.cursor-pointer').find((d) => d.text().includes('Dest 1'))!
  await dest.trigger('click')
  await wrapper.find('#repo_password').setValue('long-enough')
  await wrapper.find('#repo_password_confirm').setValue('long-enough')
}

// setUnit picks an option of the select whose trigger has the given id.
async function setUnit(wrapper: Awaited<ReturnType<typeof openCreate>>, triggerId: string, unit: string) {
  const select = wrapper.findAllComponents({ name: 'Select' }).find((s) => s.find(`#${triggerId}`).exists())!
  select.vm.$emit('update:modelValue', unit)
  await wrapper.vm.$nextTick()
}

// laptop is a policy from before restore tests existed.
const laptop = {
  id: 'p1', name: 'Laptop', agent_id: 'a1', agent_name: 'laptop', schedule: '0 2 * * *',
  sources: '[{"type":"directory","path":"/home"}]', hook_pre_backup: '', hook_post_backup: '',
  exclude_patterns: '[]', exclude_caches: false, exclude_if_present: '[]', one_file_system: false, enabled: true, resume_interrupted: true,
  notify_on_success: 'inherit', notify_on_failure: 'inherit', healthcheck_url: '',
  restore_test_mode: 'off', restore_test_schedule: '', restore_test_max_bytes: 2 ** 30, restore_test_healthcheck_url: '',
  last_restore_test_at: null, last_restore_test_status: '', last_restore_test_passed_at: null, restore_test_overdue: false,
  limit_upload_kib: 1536, limit_download_kib: 10240,
  stale_after_hours: 0, stale_limit_hours: 0, stale_since: null,
  destinations: [], last_run_at: null, next_run_at: null, created_at: '', updated_at: '',
} satisfies Policy

// openFrom mounts the sheet to edit or clone a stored policy. It reloads the
// full record when it opens.
async function openFrom(policy: Policy, prop: 'policy' | 'cloneFrom' = 'policy') {
  const fallback = vi.mocked(api).getMockImplementation()!
  vi.mocked(api).mockImplementation(async (url: string, opts?: unknown) =>
    url === '/api/v1/policies/p1' ? { data: policy } : fallback(url, opts as never))
  const { wrapper } = await mountPage(PolicySheet, {
    props: { open: true, policy: null, [prop]: policy },
    stubs: { AsyncCombobox: true },
  })
  await flushPromises()
  return wrapper
}

describe('PolicySheet', () => {
  beforeEach(mockApi)

  it('shows every missing field of a new policy and sends nothing', async () => {
    const wrapper = await openCreate()
    await submitForm(wrapper)

    expect(wrapper.text()).toContain('Name is required')
    expect(wrapper.text()).toContain('Agent is required')
    expect(wrapper.text()).toContain('Path is required')
    expect(wrapper.text()).toContain('At least one destination is required')
    expect(wrapper.text()).toContain('Repository password must be at least 8 characters')
    expect(createBody()).toBeUndefined()
  })

  it('shows a source error only once the form is submitted', async () => {
    // Mounted closed and then opened, as in the app: opening resets the form,
    // and vee-validate validates it silently afterwards.
    const { wrapper } = await mountPage(PolicySheet, {
      props: { open: false, policy: null },
      stubs: { AsyncCombobox: true },
    })
    await wrapper.setProps({ open: true })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Path is required')

    await submitForm(wrapper)
    expect(wrapper.text()).toContain('Path is required')
  })

  it('rejects a repository password confirmation that does not match', async () => {
    const wrapper = await openCreate()
    await wrapper.find('#repo_password').setValue('long-enough')
    await wrapper.find('#repo_password_confirm').setValue('different')
    await submitForm(wrapper)

    expect(wrapper.text()).toContain('Passwords do not match')
    expect(createBody()).toBeUndefined()
  })

  it('creates the policy with valid values', async () => {
    const wrapper = await openCreate()
    await wrapper.find('#policy-name').setValue('Nightly')
    wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'a1')
    await wrapper.find('#source-path-0').setValue('/var/lib/data')
    const dest = wrapper.findAll('div.cursor-pointer').find((d) => d.text().includes('Dest 1'))!
    await dest.trigger('click')
    await wrapper.find('#repo_password').setValue('long-enough')
    await wrapper.find('#repo_password_confirm').setValue('long-enough')
    await submitForm(wrapper)

    const body = createBody()
    expect(body).toMatchObject({
      name: 'Nightly',
      agent_id: 'a1',
      schedule: '0 2 * * *',
      repo_password: 'long-enough',
      destinations: [{ destination_id: 'd1', priority: 1 }],
    })
    expect(JSON.parse(body!.sources as string)).toEqual([{ type: 'directory', path: '/var/lib/data', label: '' }])
  })

  describe('local destination of another machine', () => {
    async function openWith(dest: Record<string, unknown>) {
      vi.mocked(api).mockImplementation(async (url: string) => url.startsWith('/api/v1/destinations?')
        ? { data: { items: [{ id: 'd1', name: 'Dest 1', type: 'local', enabled: true, ...dest }], total: 1 } }
        : { data: {} })
      const wrapper = await openCreate()
      await wrapper.findAll('div.cursor-pointer').find((d) => d.text().includes('Dest 1'))!.trigger('click')
      return wrapper
    }
    const warning = '[data-testid="local-elsewhere"]'

    it('warns once the policy agent is not the one that maintains it', async () => {
      const wrapper = await openWith({ retention_agent_id: 'nas', retention_agent_name: 'nas-01' })
      expect(wrapper.find(warning).exists()).toBe(false)

      wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'laptop')
      await wrapper.vm.$nextTick()
      expect(wrapper.find(warning).text()).toContain('nas-01')

      wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'nas')
      await wrapper.vm.$nextTick()
      expect(wrapper.find(warning).exists()).toBe(false)
    })

    it.each([
      ['a remote destination', { type: 'sftp', retention_agent_id: 'nas', retention_agent_name: 'nas-01' }],
      ['a local one without a maintenance agent', { retention_agent_id: '', retention_agent_name: '' }],
    ])('does not warn for %s', async (_, dest) => {
      const wrapper = await openWith(dest)
      wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'laptop')
      await wrapper.vm.$nextTick()
      expect(wrapper.find(warning).exists()).toBe(false)
    })
  })

  describe('exclude options', () => {
    it('sends them off by default', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await submitForm(wrapper)

      expect(createBody()).toMatchObject({
        exclude_if_present: '[]',
        exclude_caches: false,
        one_file_system: false,
      })
    })

    it('sends the values set', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await openExclusions(wrapper)
      await wrapper.find('#exclude-if-present').setValue('.nobackup\n# a comment\n\nCACHEDIR.TAG:Signature')
      await wrapper.find('#exclude-caches').trigger('click')
      await wrapper.find('#one-file-system').trigger('click')
      await submitForm(wrapper)

      const body = createBody()
      expect(body).toMatchObject({ exclude_caches: true, one_file_system: true })
      expect(JSON.parse(body!.exclude_if_present as string)).toEqual(['.nobackup', 'CACHEDIR.TAG:Signature'])
    })

    it('rejects an exclude-if-present entry without a file name', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await openExclusions(wrapper)
      await wrapper.find('#exclude-if-present').setValue(':Signature')
      await submitForm(wrapper)

      expect(wrapper.text()).toContain('Each line needs a file name before ":"')
      expect(createBody()).toBeUndefined()
    })
  })

  describe('overdue alert', () => {
    // setStaleMode picks the mode of the policy's staleness alert.
    async function setStaleMode(wrapper: Awaited<ReturnType<typeof openCreate>>, mode: string) {
      wrapper.findComponent({ name: 'StaleAlertField' }).findComponent({ name: 'Select' }).vm.$emit('update:modelValue', mode)
      await wrapper.vm.$nextTick()
    }

    it('rejects a custom limit out of range', async () => {
      const wrapper = await openCreate()
      await openAdvanced(wrapper)
      await setStaleMode(wrapper, 'custom')
      await wrapper.find('#policy-stale-hours').setValue('9000')
      await submitForm(wrapper)

      expect(wrapper.text()).toContain('Must be a whole number between 1 and 8760')
      expect(createBody()).toBeUndefined()
    })

    it('ignores the hours of an alert that is off', async () => {
      const wrapper = await openCreate()
      await openAdvanced(wrapper)
      await setStaleMode(wrapper, 'custom')
      await wrapper.find('#policy-stale-hours').setValue('')
      await setStaleMode(wrapper, 'off')
      await submitForm(wrapper)

      expect(wrapper.text()).not.toContain('Must be a whole number between 1 and 8760')
      expect(wrapper.text()).not.toContain('A value is required')
    })
  })

  it('rejects a repository password shorter than the server minimum', async () => {
    const wrapper = await openCreate()
    await wrapper.find('#repo_password').setValue('1234567')
    await wrapper.find('#repo_password_confirm').setValue('1234567')
    await submitForm(wrapper)

    expect(wrapper.text()).toContain('Repository password must be at least 8 characters')
  })

  describe('docker volume source', () => {
    // asDockerVolume switches source row 0 to the docker-volume type, as the
    // type selector does. The agent has no Docker, so only the manual name
    // input is offered.
    async function asDockerVolume(wrapper: Awaited<ReturnType<typeof openCreate>>) {
      wrapper.findAllComponents({ name: 'Select' })[0]!.vm.$emit('update:modelValue', 'docker-volume')
      await wrapper.vm.$nextTick()
    }

    it('requires a ticked volume or a typed name', async () => {
      const wrapper = await openCreate()
      await asDockerVolume(wrapper)
      await submitForm(wrapper)

      expect(wrapper.text()).toContain('Select at least one volume or enter its name')
    })

    it('accepts a volume name typed by hand', async () => {
      const wrapper = await openCreate()
      await asDockerVolume(wrapper)
      await wrapper.find('#source-path-0').setValue('postgres_data')
      await submitForm(wrapper)

      expect(wrapper.text()).not.toContain('Select at least one volume or enter its name')
    })
  })

  describe('hook timeout', () => {
    // enablePreHook opens the advanced options and switches the pre-backup
    // hook on, as an admin does. The switch is waited for, not looked up once,
    // so the test does not depend on when the section's content mounts.
    async function enablePreHook(wrapper: Awaited<ReturnType<typeof openCreate>>) {
      useAuthStore().user = { role: 'admin' } as User
      await wrapper.find('#policy-section-advanced button[aria-expanded]').trigger('click')
      const preHook = await vi.waitFor(() => {
        const found = wrapper.findAllComponents({ name: 'Switch' })
          .find((s) => s.element.parentElement?.textContent?.includes('Pre-backup'))
        if (!found) throw new Error('the pre-backup hook switch is not rendered yet')
        return found
      })
      preHook.vm.$emit('update:modelValue', true)
      await wrapper.vm.$nextTick()
    }

    it.each([
      ['empty', '', 'A value is required'],
      ['above 24 hours', '86401', 'Must be a whole number between 0 and 86400'],
    ])('rejects an %s timeout', async (_, value, message) => {
      const wrapper = await openCreate()
      await enablePreHook(wrapper)
      await wrapper.find('#hook-pre-timeout').setValue(value)
      await submitForm(wrapper)

      expect(wrapper.text()).toContain(message)
    })

    it('ignores the timeout of a disabled hook', async () => {
      const wrapper = await openCreate()
      await enablePreHook(wrapper)
      await wrapper.find('#hook-pre-timeout').setValue('')
      const preHook = wrapper.findAllComponents({ name: 'Switch' })
        .find((s) => s.element.parentElement?.textContent?.includes('Pre-backup'))!
      preHook.vm.$emit('update:modelValue', false)
      await submitForm(wrapper)

      expect(wrapper.text()).not.toContain('A value is required')
    })
  })

  describe('bandwidth limits', () => {
    it('sends no limit by default', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await submitForm(wrapper)

      expect(createBody()).toMatchObject({ limit_upload_kib: 0, limit_download_kib: 0 })
    })

    it('sends the limits in KiB/s', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await openAdvanced(wrapper)
      await wrapper.find('#limit-upload').setValue('512')
      await wrapper.find('#limit-download').setValue('10')
      await setUnit(wrapper, 'limit-download-unit', 'MiB')
      await submitForm(wrapper)

      expect(createBody()).toMatchObject({ limit_upload_kib: 512, limit_download_kib: 10240 })
    })

    it.each([
      ['empty', '', 'KiB', 'A value is required'],
      ['negative', '-1', 'KiB', 'Must be a whole number between 0 and 10485760'],
      ['fractional', '1.5', 'MiB', 'Must be a whole number between 0 and 10485760'],
      ['above 10 GiB/s in MiB/s', '10241', 'MiB', 'Must be a whole number between 0 and 10240'],
    ])('rejects a limit that is %s', async (_, value, unit, message) => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await openAdvanced(wrapper)
      await wrapper.find('#limit-upload').setValue(value)
      await setUnit(wrapper, 'limit-upload-unit', unit)
      await submitForm(wrapper)

      expect(wrapper.text()).toContain(message)
      expect(createBody()).toBeUndefined()
    })

    it('shows a stored limit in the largest whole unit', async () => {
      const wrapper = await openFrom({ ...laptop, stale_after_hours: -1, stale_limit_hours: 48 })
      await openAdvanced(wrapper)

      expect((wrapper.find('#limit-upload').element as HTMLInputElement).value).toBe('1536')
      expect(wrapper.find('#limit-upload-unit').text()).toContain('KiB/s')
      expect((wrapper.find('#limit-download').element as HTMLInputElement).value).toBe('10')
      expect(wrapper.find('#limit-download-unit').text()).toContain('MiB/s')
    })
  })

  describe('sections', () => {
    it('names the sections that need attention after a failed save', async () => {
      const wrapper = await openCreate()
      expect(wrapper.find('[data-testid="form-error-summary"]').exists()).toBe(false)

      await submitForm(wrapper)

      const summary = wrapper.find('[data-testid="form-error-summary"]')
      expect(summary.findAll('button').map((b) => b.text())).toEqual(['General', 'Sources', 'Destinations', 'Password'])
      expect(wrapper.find('[data-testid="section-link-policy-section-schedule"]').text()).not.toContain('has errors')
      expect(wrapper.find('[data-testid="section-link-policy-section-sources"]').text()).toContain('has errors')
    })

    it('leaves the repository password out of an edit', async () => {
      const { wrapper } = await mountPage(PolicySheet, {
        props: { open: true, policy: { id: 'p1', name: 'Nightly', agent_id: 'a1', agent_name: 'web-01', schedule: '0 2 * * *', sources: '[]', enabled: true } },
        stubs: { AsyncCombobox: true },
      })
      const links = wrapper.findAll('[data-testid^="section-link-"]').map((l) => l.text())
      expect(links).toEqual(['General', 'Sources', 'Schedule', 'Destinations', 'Restore test', 'Advanced'])
      expect(wrapper.find('#repo_password').exists()).toBe(false)
    })

    it('keeps the advanced options closed and says what they hold', async () => {
      const wrapper = await openCreate()
      expect(wrapper.find('#policy-healthcheck-url').exists()).toBe(false)
      expect(wrapper.find('[data-testid="section-summary"]').text()).toBe('Using the defaults')
    })

    it('opens the advanced options when a field inside fails', async () => {
      const wrapper = await openCreate()
      useAuthStore().user = { role: 'admin' } as User
      const advanced = wrapper.find('#policy-section-advanced button[aria-expanded]')
      await advanced.trigger('click')
      await wrapper.find('#policy-healthcheck-url').setValue('not a url')
      await advanced.trigger('click')
      expect(wrapper.find('#policy-healthcheck-url').exists()).toBe(false)

      await submitForm(wrapper)

      expect(wrapper.find('#policy-healthcheck-url').exists()).toBe(true)
      expect(wrapper.find('[data-testid="form-error-summary"]').text()).toContain('Advanced')
    })

    it('counts the exclude patterns while they are folded away', async () => {
      const wrapper = await openCreate()
      const excludes = wrapper.findAll('button').find((b) => b.text().startsWith('Exclusions'))!
      expect(excludes.text()).toContain('Nothing excluded')
      await excludes.trigger('click')
      const area = await vi.waitFor(() => {
        const found = wrapper.find('#exclude-patterns')
        if (!found.exists()) throw new Error('the exclude patterns are not rendered yet')
        return found
      })
      await area.setValue('*.log\n# a comment\n**/.cache')
      await excludes.trigger('click')
      await vi.waitFor(() => expect(excludes.text()).toContain('2 patterns'))
    })
  })

  describe('restore tests', () => {
    const tested = {
      ...laptop, restore_test_mode: 'restore_verify', restore_test_schedule: '0 6 1 * *',
      restore_test_max_bytes: 300 * 2 ** 20, destinations: [{
        destination_id: 'd1', destination_name: 'Dest 1', priority: 1, last_restore_test_at: null,
        last_restore_test_status: '', last_restore_test_job_id: '', last_restore_test_passed_at: null,
      }],
    } satisfies Policy

    // signIn sets the role of the user of the sheet mounted last.
    function signIn(role: 'admin' | 'user') {
      useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
    }

    function restoreTestFields(body: Record<string, unknown> | undefined) {
      return Object.fromEntries(Object.entries(body ?? {}).filter(([key]) => key.startsWith('restore_test_')))
    }

    it('tests a new policy every Sunday by default', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await submitForm(wrapper)
      expect(restoreTestFields(createBody())).toEqual({
        restore_test_mode: 'restore', restore_test_schedule: '0 5 * * 0', restore_test_max_bytes: 2 ** 30,
      })
    })

    it('sends the values an admin set', async () => {
      const wrapper = await openCreate()
      signIn('admin')
      await fillValid(wrapper)
      await setUnit(wrapper, 'restore-test-mode', 'restore_verify')
      await wrapper.find('#restore-test-schedule').setValue('30 4 * * *')
      await wrapper.find('#restore-test-size').setValue('500')
      await setUnit(wrapper, 'restore-test-size-unit', 'MiB')
      await wrapper.find('#restore-test-healthcheck-url').setValue('https://hc.example.com/abc')
      await submitForm(wrapper)
      expect(restoreTestFields(createBody())).toEqual({
        restore_test_mode: 'restore_verify', restore_test_schedule: '30 4 * * *',
        restore_test_max_bytes: 500 * 2 ** 20, restore_test_healthcheck_url: 'https://hc.example.com/abc',
      })
    })

    it('hides and ignores the details while the tests are off', async () => {
      const wrapper = await openCreate()
      await fillValid(wrapper)
      await wrapper.find('#restore-test-size').setValue('')
      await setUnit(wrapper, 'restore-test-mode', 'off')
      expect(wrapper.find('#restore-test-schedule').exists()).toBe(false)
      await submitForm(wrapper)
      expect(restoreTestFields(createBody())).toEqual({ restore_test_mode: 'off' })
    })

    it.each([
      ['no schedule', 'restore-test-schedule', '', 'Schedule is required'],
      ['no size', 'restore-test-size', '', 'A value is required'],
      ['a size above 1 TiB', 'restore-test-size', '1025', 'Must be a whole number between 1 and 1024'],
      ['a fractional size', 'restore-test-size', '1.5', 'Must be a whole number between 1 and 1024'],
      ['a ping URL that is no URL', 'restore-test-healthcheck-url', 'hc-ping.com/abc', 'http'],
    ])('rejects %s', async (_, field, value, message) => {
      const wrapper = await openCreate()
      signIn('admin')
      await fillValid(wrapper)
      await wrapper.find(`#${field}`).setValue(value)
      await submitForm(wrapper)
      expect(wrapper.find('[data-testid="restore-test-section"] [data-slot="field-error"]').text()).toContain(message)
      expect(createBody()).toBeUndefined()
    })

    it('leaves an existing policy off, with the defaults ready', async () => {
      const wrapper = await openFrom(laptop)
      expect(wrapper.find('#restore-test-schedule').exists()).toBe(false)
      await setUnit(wrapper, 'restore-test-mode', 'restore')
      expect((wrapper.find('#restore-test-schedule').element as HTMLInputElement).value).toBe('0 5 * * 0')
      expect((wrapper.find('#restore-test-size').element as HTMLInputElement).value).toBe('1')
    })

    it.each<[string, Policy, Record<string, unknown>]>([
      ['the settings of the source', tested, {
        restore_test_mode: 'restore_verify', restore_test_schedule: '0 6 1 * *', restore_test_max_bytes: 300 * 2 ** 20,
      }],
      ['tests that are off', { ...tested, restore_test_mode: 'off' }, { restore_test_mode: 'off' }],
    ])('clones %s', async (_, source, want) => {
      const wrapper = await openFrom(source, 'cloneFrom')
      await wrapper.find('#repo_password').setValue('long-enough')
      await wrapper.find('#repo_password_confirm').setValue('long-enough')
      await submitForm(wrapper)
      expect(restoreTestFields(createBody())).toEqual(want)
    })

    it('warns when the agent is too old, unless the tests are off', async () => {
      const wrapper = await openCreate()
      const warning = '[data-testid="restore-test-agent-warning"]'
      const agents = wrapper.findComponent({ name: 'AsyncCombobox' })
      agents.vm.$emit('update:item', { id: 'a1', name: 'web-01', restore_test_available: false })
      await wrapper.vm.$nextTick()
      expect(wrapper.find(warning).text()).toContain('web-01')

      await setUnit(wrapper, 'restore-test-mode', 'off')
      expect(wrapper.find(warning).exists()).toBe(false)
    })
  })
})
