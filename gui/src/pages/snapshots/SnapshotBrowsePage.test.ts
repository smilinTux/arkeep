import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Agent, Snapshot, SnapshotFileEntry, User } from '@/types'
import FileVersions from '@/components/snapshots/FileVersions.vue'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import SnapshotBrowsePage from './SnapshotBrowsePage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const snapshot = {
  id: 's1', agent_id: 'a1', agent_name: 'nas-01', restic_snapshot_id: '28792f32abcd', policy_name: 'Photo library',
  destination_name: 'Primary NAS', destination_type: 'local', destination_deleted: false, repo_password_required: false,
  hostname: 'nas-01', is_imported: false, created_at: '2026-12-03T02:40:00Z', paths: ['/home/ana/photos'], summary: null,
} as unknown as Snapshot

const entry = (path: string, type: 'file' | 'dir' = 'file'): SnapshotFileEntry => ({ path, type, size: 2048, mtime: '2026-12-01T10:00:00Z' })

interface Setup {
  agent?: Partial<Agent>
  online?: Partial<Agent>[]
  listings?: Record<string, SnapshotFileEntry[]>
  snap?: Partial<Snapshot>
}

// mountBrowse answers the page's API calls: the snapshot, its agent, the
// online agents and one listing per folder ('' is the root).
async function mountBrowse({ agent = { id: 'a1', name: 'nas-01', status: 'online' }, online = [], listings = {}, snap = {} }: Setup = {}) {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.startsWith('/api/v1/agents/')) return { data: agent }
    if (url.startsWith('/api/v1/agents?')) return { data: { items: online, total: online.length } }
    if (url === '/api/v1/snapshots/s0') return { data: { ...snapshot, id: 's0', restic_snapshot_id: 'older0000' } }
    if (url.includes('/browse?')) {
      const path = new URLSearchParams(url.split('?')[1]).get('path') ?? ''
      return { data: { entries: listings[path] ?? [] } }
    }
    return { data: { ...snapshot, ...snap } }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'admin@example.com', display_name: 'Admin', role: 'admin' } as User
  const { wrapper, router } = await mountPage(SnapshotBrowsePage, { pinia, stubs: { RestoreSheet: true, FileVersions: true, AsyncCombobox: true } })
  return { wrapper, router }
}

function browsedPaths(): string[] {
  return vi.mocked(api).mock.calls
    .map(([url]) => url as string)
    .filter((url) => url.includes('/browse?'))
    .map((url) => new URLSearchParams(url.split('?')[1]).get('path') ?? '')
}

describe('SnapshotBrowsePage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
  })

  it('opens at the backed-up folder with breadcrumbs up to the root', async () => {
    const { wrapper } = await mountBrowse({
      listings: { '/home/ana/photos': [entry('/home/ana/photos/2026', 'dir'), entry('/home/ana/photos/a.jpg')] },
    })

    expect(browsedPaths()).toEqual(['/home/ana/photos'])
    const crumbs = wrapper.find('nav[aria-label="Folder path"]').text()
    expect(crumbs).toContain('home')
    expect(crumbs).toContain('photos')
    expect(wrapper.findAll('[role="treeitem"]')).toHaveLength(2)
  })

  it('steps up from a backed-up file to its folder', async () => {
    const { wrapper } = await mountBrowse({
      snap: { paths: ['/etc/app.conf'] },
      listings: { '/etc': [entry('/etc/app.conf')] },
    })

    expect(browsedPaths()).toEqual(['/etc/app.conf', '/etc'])
    expect(wrapper.findAll('[role="treeitem"]')).toHaveLength(1)
  })

  it('reads through an online agent when the snapshot agent is offline', async () => {
    const { wrapper } = await mountBrowse({
      agent: { id: 'a1', name: 'nas-01', status: 'offline' },
      online: [{ id: 'a2', name: 'web-01', status: 'online' }],
      listings: { '/home/ana/photos': [entry('/home/ana/photos/a.jpg')] },
    })

    const browse = vi.mocked(api).mock.calls.map(([url]) => url as string).find((url) => url.includes('/browse?'))
    expect(browse).toContain('agent_id=a2')
    expect(wrapper.text()).toContain('nas-01 is offline, so the files are read through web-01.')
  })

  it('says so when no agent is online', async () => {
    const { wrapper } = await mountBrowse({ agent: { id: 'a1', name: 'nas-01', status: 'offline' } })

    expect(browsedPaths()).toEqual([])
    expect(wrapper.text()).toContain('No agent is online')
    expect(wrapper.text()).toContain('Primary NAS')
  })

  it('moves up a folder and back to the root', async () => {
    const { wrapper } = await mountBrowse({
      listings: {
        '/home/ana/photos': [entry('/home/ana/photos/a.jpg')],
        '/home/ana': [entry('/home/ana/photos', 'dir'), entry('/home/ana/notes.txt')],
      },
    })

    await wrapper.find('button[aria-label="Up one folder"]').trigger('click')
    await vi.waitFor(() => expect(browsedPaths()).toEqual(['/home/ana/photos', '/home/ana']))
    expect(wrapper.findAll('[role="treeitem"]')).toHaveLength(2)
  })

  it('sums the selected files in the selection bar', async () => {
    const { wrapper } = await mountBrowse({
      listings: { '/home/ana/photos': [entry('/home/ana/photos/2026', 'dir'), entry('/home/ana/photos/a.jpg'), entry('/home/ana/photos/b.jpg')] },
    })

    const items = wrapper.findAll('[role="treeitem"]')
    await items[1]!.trigger('keydown', { key: ' ' })
    await items[2]!.trigger('keydown', { key: ' ' })
    await items[0]!.trigger('keydown', { key: ' ' })

    const bar = wrapper.find('[role="region"][aria-label="Selection"]')
    expect(bar.text()).toContain('3 items selected')
    expect(bar.text()).toContain('2 files, 4 KB')
    expect(bar.text()).toContain('1 folder')
  })

  it('shows the versions of a selected file and restores one from its snapshot', async () => {
    const { wrapper } = await mountBrowse({
      listings: { '/home/ana/photos': [entry('/home/ana/photos/2026', 'dir'), entry('/home/ana/photos/a.jpg')] },
    })
    const items = wrapper.findAll('[role="treeitem"]')
    const bar = () => wrapper.find('[role="region"][aria-label="Selection"]')

    await items[0]!.trigger('keydown', { key: ' ' })
    expect(bar().find('button[aria-label="Versions"]').exists()).toBe(false)
    await items[0]!.trigger('keydown', { key: ' ' })
    await items[1]!.trigger('keydown', { key: ' ' })
    await bar().find('button[aria-label="Versions"]').trigger('click')

    const versions = wrapper.findComponent(FileVersions)
    expect(versions.props()).toMatchObject({ open: true, path: '/home/ana/photos/a.jpg', agentId: 'a1' })

    versions.vm.$emit('restore', 's0')
    await flushPromises()
    const restore = wrapper.findComponent(RestoreSheet)
    expect(restore.props('open')).toBe(true)
    expect(restore.props('presetPaths')).toEqual(['/home/ana/photos/a.jpg'])
    expect((restore.props('snapshot') as Snapshot).id).toBe('s0')
    expect(versions.props('open')).toBe(false)
  })
})
