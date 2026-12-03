import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Snapshot, SnapshotDiffResponse, User } from '@/types'
import FileVersions from '@/components/snapshots/FileVersions.vue'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import SnapshotComparePage from './SnapshotComparePage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const snap = (id: string, restic: string, at: string) => ({
  id, agent_id: 'a1', agent_name: 'nas-01', restic_snapshot_id: restic, policy_name: 'Documents',
  destination_id: 'd1', destination_name: 'Primary NAS', destination_type: 'local', destination_deleted: false,
  repo_password_required: false, hostname: 'nas-01', is_imported: false, created_at: at, paths: ['/home/ana/docs'], summary: null,
}) as unknown as Snapshot

const t1 = snap('t1', '2236003eaaaa', '2026-12-03T09:00:00Z')
const b1 = snap('b1', 'da7180b0aaaa', '2026-12-01T09:00:00Z')
const b0 = snap('b0', '4de4a4e9aaaa', '2026-11-27T09:00:00Z')
const p1 = { ...snap('p1', '0a7c9a4eaaaa', '2026-12-02T09:00:00Z'), policy_name: 'Photo library' } as Snapshot

const answer = (base: Snapshot, target: Snapshot): SnapshotDiffResponse => ({
  base: { id: base.id, restic_snapshot_id: base.restic_snapshot_id, created_at: base.created_at },
  target: { id: target.id, restic_snapshot_id: target.restic_snapshot_id, created_at: target.created_at },
  diff: {
    changes: [
      { path: '/home/ana/docs/old-draft.md', kind: 'removed', type: 'file', size_before: 1024 },
      { path: '/home/ana/docs/report.xlsx', kind: 'modified', type: 'file', size_before: 1024, size_after: 3072 },
    ],
    truncated: false,
    counts: { removed: 1, modified: 1 },
    added: { files: 0, dirs: 0, bytes: 2048 },
    removed: { files: 1, dirs: 0, bytes: 1024 },
  },
})

interface Setup {
  path?: string
  diff?: (url: URL) => SnapshotDiffResponse
}

async function mountCompare({ path = '/snapshots/t1/compare', diff }: Setup = {}) {
  const all = [t1, p1, b1, b0]
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.startsWith('/api/v1/agents/')) return { data: { id: 'a1', name: 'nas-01', status: 'online' } }
    if (url.startsWith('/api/v1/snapshots?')) return { data: { items: all, total: all.length } }
    if (url.includes('/diff?')) {
      const u = new URL(url, 'http://x')
      if (diff) return { data: diff(u) }
      const base = all.find((s) => s.id === u.searchParams.get('base')) ?? b1
      const target = all.find((s) => u.pathname.includes(`/${s.id}/`))!
      return { data: answer(base, target) }
    }
    const id = url.split('/').pop()
    return { data: all.find((s) => s.id === id) }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'admin@example.com', display_name: 'Admin', role: 'admin' } as User
  return mountPage(SnapshotComparePage, {
    path, pinia, props: { id: 't1' },
    stubs: { RestoreSheet: true, FileVersions: true, AsyncCombobox: true },
  })
}

function diffCalls(): URL[] {
  return vi.mocked(api).mock.calls
    .map(([url]) => url as string)
    .filter((url) => url.includes('/diff?'))
    .map((url) => new URL(url, 'http://x'))
}

describe('SnapshotComparePage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
  })

  it('compares with the previous snapshot by default and records it in the address', async () => {
    const { wrapper, router } = await mountCompare()

    const [call] = diffCalls()
    expect(call!.pathname).toBe('/api/v1/snapshots/t1/diff')
    expect(call!.searchParams.get('agent_id')).toBe('a1')
    expect(call!.searchParams.has('base')).toBe(false)
    expect(router.currentRoute.value.query.base).toBe('b1')
    expect(wrapper.find('[data-testid="compare-from"]').text()).toContain('da7180b0')
    expect(wrapper.find('[data-testid="compare-to"]').text()).toContain('2236003e')
    expect(wrapper.findAll('li[data-kind]')).toHaveLength(2)
    expect(wrapper.text()).toContain('Documents')
  })

  it('groups the snapshots to pick by policy, the compared series first', async () => {
    const { wrapper } = await mountCompare()

    const from = wrapper.find('[data-testid="compare-from"]').element.closest('div')!
    const labels = [...from.querySelectorAll('[data-slot="select-label"]')].map((l) => l.textContent?.trim())
    expect(labels).toEqual(['Documents', 'Photo library'])
  })

  it('compares with the base in the address', async () => {
    await mountCompare({ path: '/snapshots/t1/compare?base=b0' })
    expect(diffCalls()[0]!.searchParams.get('base')).toBe('b0')
  })

  it('swaps From and To and notes that the changes read backwards', async () => {
    const { wrapper } = await mountCompare()

    await wrapper.find('button[aria-label="Swap From and To"]').trigger('click')
    await flushPromises()

    const last = diffCalls().at(-1)!
    expect(last.pathname).toBe('/api/v1/snapshots/b1/diff')
    expect(last.searchParams.get('base')).toBe('t1')
    expect(wrapper.text()).toContain('From is newer than To')
  })

  it('explains when the snapshot is the first of its series', async () => {
    const { wrapper } = await mountCompare({
      diff: () => {
        throw Object.assign(new Error('422'), { status: 422 })
      },
    })
    expect(wrapper.text()).toContain('Nothing earlier to compare with')
    expect(wrapper.text()).toContain('Primary NAS')
  })

  it('offers a retry when the comparison fails', async () => {
    const { wrapper } = await mountCompare({
      diff: () => {
        throw Object.assign(new Error('boom'), { status: 502 })
      },
    })
    expect(wrapper.text()).toContain('Failed to compare the snapshots.')
    expect(wrapper.findAll('button').some((b) => b.text() === 'Retry')).toBe(true)
  })

  it('restores a removed file from the earlier snapshot', async () => {
    const { wrapper } = await mountCompare()

    await wrapper.find('button[aria-label="Restore old-draft.md from the earlier snapshot"]').trigger('click')
    await flushPromises()

    const sheet = wrapper.findComponent(RestoreSheet)
    expect(sheet.props('open')).toBe(true)
    expect(sheet.props('snapshot')).toMatchObject({ id: 'b1' })
    expect(sheet.props('presetPaths')).toEqual(['/home/ana/docs/old-draft.md'])
    expect(sheet.props('presetAgent')).toEqual({ id: 'a1', name: 'nas-01' })
  })

  it('opens the versions of a modified file from the newer snapshot', async () => {
    const { wrapper } = await mountCompare()

    await wrapper.find('button[aria-label="Versions of report.xlsx"]').trigger('click')
    await flushPromises()

    const versions = wrapper.findComponent(FileVersions)
    expect(versions.props('open')).toBe(true)
    expect(versions.props('snapshot')).toMatchObject({ id: 't1' })
    expect(versions.props('path')).toBe('/home/ana/docs/report.xlsx')
  })
})
