import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import type { DiffChange, SnapshotDiffResponse } from '@/types'
import SnapshotDiff from './SnapshotDiff.vue'

const diff: SnapshotDiffResponse['diff'] = {
  changes: [
    { path: '/home/ana/docs/new.md', kind: 'added', type: 'file', size_after: 2048 },
    { path: '/home/ana/docs/old-draft.md', kind: 'removed', type: 'file', size_before: 1024 },
    { path: '/home/ana/docs/report.xlsx', kind: 'modified', type: 'file', size_before: 1024, size_after: 3072 },
    { path: '/home/ana/photos/a.jpg', kind: 'added', type: 'file', size_after: 4096 },
  ],
  truncated: false,
  counts: { added: 2, removed: 1, modified: 1 },
  added: { files: 2, dirs: 0, bytes: 1048576 },
  removed: { files: 1, dirs: 0, bytes: 0 },
}

const rows = (w: Awaited<ReturnType<typeof mountPage>>['wrapper']) => w.findAll('li[data-kind]')
const chip = (w: Awaited<ReturnType<typeof mountPage>>['wrapper'], label: string) =>
  w.findAll('button[aria-pressed]').find((b) => b.text().startsWith(label))!

describe('SnapshotDiff', () => {
  it('sums up the changes and describes the bar', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, { props: { diff } })

    const tile = (k: string) => wrapper.find(`[data-kind="${k}"]`).text()
    expect(tile('added')).toContain('2')
    expect(tile('added')).toContain('1 MB of new data')
    expect(tile('removed')).toContain('1')
    expect(wrapper.find('[role="img"]').attributes('aria-label')).toBe('2 files added, 1 file removed, 1 file modified')
  })

  it('lists each change with its sizes', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, { props: { diff } })

    expect(rows(wrapper)).toHaveLength(4)
    const modified = rows(wrapper).find((r) => r.attributes('data-kind') === 'modified')!
    expect(modified.text()).toContain('report.xlsx')
    expect(modified.text()).toContain('/home/ana/docs')
    expect(modified.text()).toMatch(/1 KB\s*→\s*3 KB/)
    expect(modified.text()).toContain('+2 KB')
    expect(modified.find('.sr-only').text()).toContain('Modified')
  })

  it('filters by kind and by path', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, { props: { diff } })

    await chip(wrapper, 'Added').trigger('click')
    expect(chip(wrapper, 'Added').attributes('aria-pressed')).toBe('true')
    expect(rows(wrapper).map((r) => r.attributes('data-kind'))).toEqual(['added', 'added'])

    await wrapper.find('input[type="search"]').setValue('PHOTOS')
    expect(rows(wrapper)).toHaveLength(1)
    expect(rows(wrapper)[0]!.text()).toContain('a.jpg')

    await wrapper.find('input[type="search"]').setValue('nothing-like-this')
    expect(rows(wrapper)).toHaveLength(0)
    expect(wrapper.text()).toContain('No changed file matches the filter.')
  })

  it('disables the kinds without changes', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, {
      props: { diff: { ...diff, changes: diff.changes.filter((c) => c.kind === 'added'), counts: { added: 2 } } },
    })
    expect(chip(wrapper, 'Removed').attributes('disabled')).toBeDefined()
    expect(chip(wrapper, 'All').attributes('disabled')).toBeUndefined()
  })

  it('says when nothing changed', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, {
      props: { diff: { ...diff, changes: [], counts: {}, added: { files: 0, dirs: 0, bytes: 0 }, removed: { files: 0, dirs: 0, bytes: 0 } } },
    })
    expect(wrapper.text()).toContain('No files changed between these snapshots.')
    expect(wrapper.find('[role="img"]').exists()).toBe(false)
    expect(wrapper.find('input[type="search"]').exists()).toBe(false)
  })

  it('shows long lists in pages and says when the agent cut the list short', async () => {
    const many: DiffChange[] = Array.from({ length: 450 }, (_, i) => ({ path: `/data/f${String(i).padStart(3, '0')}.bin`, kind: 'added' }))
    const { wrapper } = await mountPage(SnapshotDiff, {
      props: { diff: { ...diff, changes: many, truncated: true, counts: { added: 5000 } } },
    })

    expect(wrapper.text()).toContain('Showing the first 450 of 5,000 changed files.')
    expect(rows(wrapper)).toHaveLength(200)
    const more = wrapper.findAll('button').find((b) => b.text().startsWith('Show 200 more'))!
    expect(more.text()).toContain('250 left')
    await more.trigger('click')
    expect(rows(wrapper)).toHaveLength(400)
    await wrapper.findAll('button').find((b) => b.text().startsWith('Show 50 more'))!.trigger('click')
    expect(rows(wrapper)).toHaveLength(450)
  })

  it('offers versions and restore on each row', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, { props: { diff, actions: true } })

    await wrapper.find('button[aria-label="Versions of report.xlsx"]').trigger('click')
    await wrapper.find('button[aria-label="Restore old-draft.md from the earlier snapshot"]').trigger('click')
    expect(wrapper.emitted('versions')![0]![0]).toMatchObject({ path: '/home/ana/docs/report.xlsx' })
    expect(wrapper.emitted('restore')![0]![0]).toMatchObject({ path: '/home/ana/docs/old-draft.md', kind: 'removed' })
  })

  it('hides the row actions unless asked', async () => {
    const { wrapper } = await mountPage(SnapshotDiff, { props: { diff } })
    expect(wrapper.find('button[aria-label^="Versions of"]').exists()).toBe(false)
  })
})
