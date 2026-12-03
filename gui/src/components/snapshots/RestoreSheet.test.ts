import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { VueWrapper } from '@vue/test-utils'
import { mountPage, settle, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import type { RestorePreview, Snapshot } from '@/types'
import RestoreSheet from './RestoreSheet.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

// The live view subscribes to the job's topic; jobHandlers lets a test send
// it events.
const jobHandlers = new Set<(msg: unknown) => void>()
vi.mock('@/services/websocket', async () => {
  const { ref } = await import('vue')
  return {
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    liveUpdatesUnavailable: ref(false),
    wsClient: { subscribe: () => () => {}, onReconnect: () => () => {} },
    useWebSocket: (_topic: string, handler: (msg: unknown) => void) => {
      jobHandlers.add(handler)
    },
  }
})

const snapshot = {
  id: 's1',
  agent_id: 'a1',
  agent_name: 'host-1',
  policy_id: 'p1',
  policy_name: 'Photo library',
  destination_id: 'd1',
  destination_name: 'Primary NAS',
  restic_snapshot_id: 'abcdef1234',
  destination_type: 's3',
  destination_deleted: false,
  repo_password_required: false,
  created_at: '2026-12-03T02:40:00Z',
  paths: ['/home/ana/photos'],
  summary: null,
} as unknown as Snapshot

function previewOf(files: RestorePreview['files'], items: RestorePreview['items'] = []): RestorePreview {
  return { files, bytes: {}, items, truncated: false, warnings: [], summary: {} as RestorePreview['summary'] }
}

interface Answers {
  preview?: RestorePreview | Error
  siblings?: Snapshot[]
}

// answer makes the API mock answer each URL the sheet calls.
function answer({ preview = previewOf({ restored: 3 }), siblings = [] }: Answers = {}) {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.startsWith('/api/v1/snapshots?')) return { data: { items: siblings } }
    if (url.endsWith('/restore/preview')) {
      if (preview instanceof Error) throw preview
      return { data: preview }
    }
    if (url.endsWith('/restore')) return { data: { job_id: 'j1' } }
    if (url.startsWith('/api/v1/jobs/')) return { data: { id: 'j1', status: 'running', started_at: '2026-12-03T03:00:00Z', ended_at: null, error: '' } }
    if (url.includes('/browse')) return { data: { entries: [] } }
    return { data: {} }
  })
}

// openSheet mounts the sheet closed and opens it, as the parent does, so the
// open watcher prefills the form. The agent combobox, which loads agents from
// the API, is stubbed.
async function openSheet(overrides: Partial<Snapshot> = {}, props: Record<string, unknown> = {}) {
  const { wrapper, router } = await mountPage(RestoreSheet, {
    props: { open: false, snapshot: { ...snapshot, ...overrides }, ...props },
    stubs: { AsyncCombobox: true },
  })
  await wrapper.setProps({ open: true })
  await settle()
  return { wrapper, router }
}

async function next(wrapper: VueWrapper) {
  await wrapper.find('[data-testid="restore-next"]').trigger('click')
  await settle()
}

function current(wrapper: VueWrapper): string {
  return wrapper.find('[data-slot="stepper-item"][data-state="active"]').text()
}

function bodyOf(path: string) {
  const call = vi.mocked(api).mock.calls.find(([url]) => url === `/api/v1/snapshots/s1/${path}`)
  return call ? JSON.parse(call[1]!.body as string) : undefined
}

describe('RestoreSheet', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
    jobHandlers.clear()
    answer()
  })

  it('walks the steps, reviews a dry run of the same request and follows the job', async () => {
    const { wrapper, router } = await openSheet()
    expect(current(wrapper)).toContain('What')

    await next(wrapper)
    expect(current(wrapper)).toContain('Where')
    await next(wrapper)
    expect(current(wrapper)).toContain('How')
    await next(wrapper)
    expect(current(wrapper)).toContain('Review')

    expect(bodyOf('restore/preview')).toEqual({ agent_id: 'a1', target_path: '/tmp/arkeep-restore' })
    expect(wrapper.find('[data-testid="restore-preview"]').text()).toContain('New')
    expect(bodyOf('restore')).toBeUndefined()

    await next(wrapper)
    expect(bodyOf('restore')).toEqual({ agent_id: 'a1', target_path: '/tmp/arkeep-restore' })
    expect(wrapper.find('[data-testid="restore-progress"]').exists()).toBe(true)
    expect(wrapper.find('[role="tablist"], [data-slot="stepper"]').exists()).toBe(false)

    for (const h of jobHandlers) h({ type: 'job.log', payload: { job_id: 'j1', level: 'info', message: 'restore started', timestamp: '2026-12-03T03:00:01Z' } })
    for (const h of jobHandlers) h({ type: 'job.status', payload: { job_id: 'j1', status: 'succeeded', finished_at: '2026-12-03T03:00:09Z' } })
    await settle()
    expect(wrapper.text()).toContain('restore started')
    expect(wrapper.text()).toContain('Restore finished')

    const openJob = wrapper.findAll('button').find((b) => b.text() === 'Open job')!
    await openJob.trigger('click')
    expect(router.push).toHaveBeenCalledWith({ name: 'job-detail', params: { id: 'j1' } })
  })

  it('offers the other snapshots of the policy', async () => {
    answer({
      siblings: [
        { ...snapshot, id: 's0', restic_snapshot_id: '99999999aa', created_at: '2026-12-02T02:40:00Z' },
        { ...snapshot, id: 'other-dest', destination_id: 'd2', restic_snapshot_id: '77777777aa' },
        snapshot,
      ],
    })
    const { wrapper } = await openSheet()

    expect(vi.mocked(api).mock.calls.map(([u]) => u)).toContain('/api/v1/snapshots?policy_id=p1&destination_id=d1&limit=100')
    expect(wrapper.find('#restore-snapshot').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('77777777')
  })

  it('needs a selection when restoring selected files', async () => {
    const { wrapper } = await openSheet()
    await wrapper.find('input[name="restore-scope"][value="selected"]').setValue(true)
    await settle()
    await next(wrapper)

    expect(wrapper.text()).toContain('Select at least one file or folder')
    expect(current(wrapper)).toContain('What')
  })

  it('requires a target agent', async () => {
    const { wrapper } = await openSheet({ agent_id: '' })
    await next(wrapper)
    await next(wrapper)

    expect(wrapper.text()).toContain('Please select a target agent.')
    expect(current(wrapper)).toContain('Where')
  })

  it('requires a target path in a folder', async () => {
    const { wrapper } = await openSheet()
    await next(wrapper)
    await wrapper.find('#target-path').setValue('  ')
    await submitForm(wrapper)

    expect(wrapper.text()).toContain('Target path is required.')
    expect(current(wrapper)).toContain('Where')
  })

  it('requires the credentials of a deleted destination', async () => {
    const { wrapper } = await openSheet({ destination_deleted: true, repo_password_required: true })
    await next(wrapper)
    await next(wrapper)

    expect(wrapper.text()).toContain('Access key is required.')
    expect(wrapper.text()).toContain('Secret key is required.')
    expect(wrapper.text()).toContain('Repository password is required.')
    expect(current(wrapper)).toContain('Where')
  })

  it('sends the credentials of a deleted destination', async () => {
    const { wrapper } = await openSheet({ destination_deleted: true, repo_password_required: true })
    expect(wrapper.find('input[name="restore-scope"][value="selected"]').attributes('disabled')).toBeDefined()
    await next(wrapper)
    await wrapper.find('#restore-access-key').setValue('AK')
    await wrapper.find('#restore-secret-key').setValue('SK')
    await wrapper.find('#restore-repo-password').setValue('repo-pw')
    await next(wrapper)
    await next(wrapper)
    await next(wrapper)

    expect(bodyOf('restore')).toEqual({
      agent_id: 'a1',
      target_path: '/tmp/arkeep-restore',
      credentials: { access_key: 'AK', secret_key: 'SK' },
      repo_password: 'repo-pw',
    })
  })

  it('sends the chosen options', async () => {
    const { wrapper } = await openSheet()
    await next(wrapper)
    await next(wrapper)
    await wrapper.find('input[name="restore-overwrite"][value="if-newer"]').setValue(true)
    await wrapper.find('#restore-verify').trigger('click')
    await settle()
    await next(wrapper)

    expect(bodyOf('restore/preview')).toEqual({ agent_id: 'a1', target_path: '/tmp/arkeep-restore', overwrite: 'if-newer', verify: true })
    expect(wrapper.text()).toContain('Overwrite if newer, verifies after restoring')
  })

  it('refuses an exact match of the whole snapshot in the original location', async () => {
    const { wrapper } = await openSheet()
    await next(wrapper)
    await wrapper.find('input[name="restore-mode"][value="inplace"]').setValue(true)
    await settle()
    await next(wrapper)

    expect(wrapper.find('#restore-exact').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('needs selected files or folders')
  })

  it('asks for a typed word before a restore that deletes files', async () => {
    answer({ preview: previewOf({ updated: 1, deleted: 2 }, [{ action: 'deleted', path: '/home/ana/photos/x.jpg', size: 0 }]) })
    const { wrapper } = await openSheet({}, { presetPaths: ['/home/ana/photos'] })
    await next(wrapper)
    await wrapper.find('input[name="restore-mode"][value="inplace"]').setValue(true)
    await settle()
    await next(wrapper)
    await wrapper.find('#restore-exact').trigger('click')
    await settle()
    await next(wrapper)

    expect(wrapper.text()).toContain('It deletes 2 files that the snapshot does not have.')
    const start = wrapper.find('[data-testid="restore-next"]')
    expect(start.attributes('disabled')).toBeDefined()

    await wrapper.find('#restore-confirm').setValue('delete')
    await next(wrapper)
    expect(bodyOf('restore')).toEqual({ agent_id: 'a1', target_path: '/', include_paths: ['/home/ana/photos'], delete: true })
  })

  it('can start without a review when the dry run fails', async () => {
    answer({ preview: new Error('agent too old') })
    const { wrapper } = await openSheet()
    await next(wrapper)
    await next(wrapper)
    await next(wrapper)

    expect(wrapper.text()).toContain('The dry run failed')
    await next(wrapper)
    expect(bodyOf('restore')).toEqual({ agent_id: 'a1', target_path: '/tmp/arkeep-restore' })
  })

  it('does not start a restore the dry run finds nothing for', async () => {
    answer({ preview: previewOf({}) })
    const { wrapper } = await openSheet()
    await next(wrapper)
    await next(wrapper)
    await next(wrapper)

    expect(wrapper.text()).toContain('Nothing to restore')
    expect(wrapper.find('[data-testid="restore-next"]').attributes('disabled')).toBeDefined()
  })

  it('closes the steps after an answer that changed', async () => {
    const { wrapper } = await openSheet()
    await next(wrapper)
    await next(wrapper)
    await next(wrapper)
    const items = () => wrapper.findAll('[data-slot="stepper-item"]')
    expect(items()[3]!.attributes('data-disabled')).toBeUndefined()

    await items()[1]!.find('button').trigger('mousedown', { button: 0 })
    await settle()
    expect(current(wrapper)).toContain('Where')
    await wrapper.find('#target-path').setValue('/srv/restore')
    await settle()
    expect(items()[3]!.attributes('data-disabled')).toBeDefined()
  })
})
