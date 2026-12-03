import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage, settle } from '@/test/mount'
import { api } from '@/services/api'
import type { FileVersion, Snapshot } from '@/types'
import FileVersions from './FileVersions.vue'

vi.mock('@/services/api', async (importActual) => ({
  ...(await importActual<typeof import('@/services/api')>()),
  api: vi.fn(),
}))

const snapshot = {
  id: 's4', agent_id: 'a1', policy_name: 'Shared documents', destination_name: 'Primary NAS',
  restic_snapshot_id: 's4000000aa', created_at: '2026-11-04T02:00:00Z',
} as unknown as Snapshot

function v(id: string, day: number, size?: number): FileVersion {
  return {
    snapshot_id: id,
    restic_snapshot_id: `${id}000000aa`,
    created_at: `2026-11-0${day}T02:00:00Z`,
    present: size !== undefined,
    type: size !== undefined ? 'file' : undefined,
    size: size ?? 0,
    mtime: size === undefined ? undefined : size === 100 ? '2026-11-01T01:00:00Z' : '2026-11-03T01:00:00Z',
  }
}

// Newest first: added on day 1, changed on day 3 and kept to day 5, deleted
// on day 6.
const items = [v('s6', 6), v('s5', 5, 140), v('s4', 4, 140), v('s3', 3, 140), v('s2', 2, 100), v('s1', 1, 100)]

function answer(versions: unknown) {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.includes('/versions?')) {
      if (versions instanceof Error) throw versions
      return { data: versions }
    }
    if (url.endsWith('/download')) return { data: { url: '/api/v1/downloads/t1' } }
    return { data: {} }
  })
}

async function mountVersions() {
  const { wrapper } = await mountPage(FileVersions, {
    props: { open: true, snapshot, path: '/home/ana/documents/report.xlsx', agentId: 'a1' },
    attachTo: document.body,
    // The test router has no named routes.
    stubs: { RouterLink: true },
  })
  await settle()
  return wrapper
}

const points = (w: Awaited<ReturnType<typeof mountVersions>>) => w.findAll('[role="option"]')
const chosen = (w: Awaited<ReturnType<typeof mountVersions>>) => w.find('[role="option"][aria-selected="true"]')

describe('FileVersions', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
    answer({ path: '/home/ana/documents/report.xlsx', items, total: 6 })
  })

  it('asks for the path through the browsing agent and collapses unchanged snapshots', async () => {
    const wrapper = await mountVersions()

    expect(vi.mocked(api).mock.calls[0]![0]).toBe('/api/v1/snapshots/s4/versions?path=%2Fhome%2Fana%2Fdocuments%2Freport.xlsx&agent_id=a1')
    expect(points(wrapper).map((p) => p.attributes('data-change'))).toEqual(['added', 'changed', 'deleted'])
    expect(wrapper.text()).toContain('2 versions in 6 snapshots')
    expect(points(wrapper)[1]!.attributes('aria-label')).toContain('Changed, 140 B, 3 snapshots')
  })

  it('opens at the version of the snapshot being browsed', async () => {
    const wrapper = await mountVersions()

    expect(chosen(wrapper).attributes('data-change')).toBe('changed')
    expect(document.activeElement).toBe(chosen(wrapper).element)
    const detail = wrapper.find('[data-testid="version-detail"]').text()
    expect(detail).toContain('Version 2 of 2')
    expect(detail).toContain('+40 B from the previous version')
    expect(detail).toContain('This snapshot')
  })

  it('moves along the timeline with the arrow keys', async () => {
    const wrapper = await mountVersions()

    await chosen(wrapper).trigger('keydown', { key: 'ArrowLeft' })
    expect(chosen(wrapper).attributes('data-change')).toBe('added')
    await chosen(wrapper).trigger('keydown', { key: 'End' })
    expect(chosen(wrapper).attributes('data-change')).toBe('deleted')
    expect(wrapper.find('[data-testid="version-detail"]').text()).toContain('Not in these snapshots')
    expect(wrapper.findAll('button').some((b) => b.text().includes('Restore this version'))).toBe(false)
  })

  it('restores or downloads a version from its newest snapshot', async () => {
    const wrapper = await mountVersions()
    await points(wrapper)[0]!.trigger('click')

    const button = (label: string) => wrapper.findAll('button').find((b) => b.text().includes(label))!
    await button('Restore this version').trigger('click')
    expect(wrapper.emitted('restore')?.[0]).toEqual(['s2'])

    await button('Download').trigger('click')
    await settle()
    const call = vi.mocked(api).mock.calls.find(([url]) => url === '/api/v1/snapshots/s2/download')
    expect(call?.[1]?.body).toEqual({ path: '/home/ana/documents/report.xlsx', type: 'file', agent_id: 'a1' })
  })

  it('says when only the newest snapshots were searched', async () => {
    answer({ path: '/x', items, total: 250 })
    const wrapper = await mountVersions()
    expect(wrapper.text()).toContain('Searched the newest 6 of 250 snapshots.')
  })

  it('shows the error and tries again', async () => {
    answer(new Error('agent too old'))
    const wrapper = await mountVersions()
    expect(wrapper.text()).toContain('agent too old')

    answer({ path: '/x', items, total: 6 })
    await wrapper.findAll('button').find((b) => b.text().includes('Try again'))!.trigger('click')
    await settle()
    expect(points(wrapper)).toHaveLength(3)
  })
})
