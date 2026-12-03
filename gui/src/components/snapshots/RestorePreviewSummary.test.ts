import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import type { RestorePreview } from '@/types'
import RestorePreviewSummary from './RestorePreviewSummary.vue'

const preview: RestorePreview = {
  files: { restored: 2, updated: 1, unchanged: 40, deleted: 1 },
  bytes: { restored: 3072, updated: 2048, unchanged: 1048576 },
  items: [
    { action: 'restored', path: '/home/ana/a.jpg', size: 1024 },
    { action: 'restored', path: '/home/ana/b.jpg', size: 2048 },
    { action: 'updated', path: '/home/ana/notes.txt', size: 2048 },
    { action: 'unchanged', path: '/home/ana/c.jpg', size: 1024 },
    { action: 'deleted', path: '/home/ana/old.md', size: 0 },
  ],
  truncated: true,
  warnings: ['skipping "/var/lib/x" for in-place restore'],
  summary: {} as RestorePreview['summary'],
}

describe('RestorePreviewSummary', () => {
  it('counts every action and describes the bar', async () => {
    const { wrapper } = await mountPage(RestorePreviewSummary, { props: { preview } })

    const tile = (a: string) => wrapper.find(`[data-action="${a}"]`).text()
    expect(tile('restored')).toContain('2')
    expect(tile('restored')).toContain('3 KB')
    expect(tile('unchanged')).toContain('40')
    expect(tile('deleted')).toContain('1')
    expect(wrapper.find('[role="img"]').attributes('aria-label')).toBe('2 new files, 1 file overwritten, 40 files unchanged, 1 file deleted')
    expect(wrapper.text()).toContain('skipping "/var/lib/x"')
  })

  it('lists the files of one action at a time, new files first', async () => {
    const { wrapper } = await mountPage(RestorePreviewSummary, { props: { preview } })
    const listed = () => wrapper.findAll('ul[aria-label] li').map((li) => li.text())

    expect(listed()[0]).toContain('a.jpg')
    expect(listed()).toHaveLength(2)

    const deleted = wrapper.findAll('button[aria-pressed]').find((b) => b.text().startsWith('Deleted'))!
    await deleted.trigger('click')
    expect(deleted.attributes('aria-pressed')).toBe('true')
    expect(listed()).toEqual([expect.stringContaining('old.md')])

    const unchanged = wrapper.findAll('button[aria-pressed]').find((b) => b.text().startsWith('Unchanged'))!
    await unchanged.trigger('click')
    expect(listed().at(-1)).toContain('and 39 more files')
  })

  it('says when nothing matches', async () => {
    const { wrapper } = await mountPage(RestorePreviewSummary, {
      props: { preview: { ...preview, files: {}, items: [], warnings: [] } },
    })
    expect(wrapper.text()).toContain('Nothing to restore')
    expect(wrapper.find('[role="img"]').exists()).toBe(false)
  })
})
