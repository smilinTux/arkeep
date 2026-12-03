import { describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import type { SnapshotFileEntry } from '@/types'
import SnapshotFileTree from './SnapshotFileTree.vue'

const file = (path: string, size = 1024): SnapshotFileEntry => ({ path, type: 'file', size, mtime: '2026-12-01T10:00:00Z' })
const dir = (path: string): SnapshotFileEntry => ({ path, type: 'dir', size: 0, mtime: '2026-12-01T10:00:00Z' })

const root = [file('/p/file-10.bin'), file('/p/file-2.bin'), dir('/p/2026'), dir('/p/2025')]

async function mountTree(props: Record<string, unknown> = {}) {
  const loadChildren = vi.fn(async (path: string) =>
    path === '/p/2026' ? [file('/p/2026/b.jpg'), file('/p/2026/a.jpg')] : [],
  )
  const { wrapper } = await mountPage(SnapshotFileTree, {
    props: { entries: root, modelValue: [], loadChildren, ...props },
  })
  return { wrapper, loadChildren }
}

const names = (wrapper: Awaited<ReturnType<typeof mountTree>>['wrapper']) =>
  wrapper.findAll('[role="treeitem"]').map((li) => li.find('.truncate').text())

describe('SnapshotFileTree', () => {
  it('is a tree with folders first and names in natural order', async () => {
    const { wrapper } = await mountTree()

    expect(wrapper.find('[role="tree"]').exists()).toBe(true)
    expect(names(wrapper)).toEqual(['2025', '2026', 'file-2.bin', 'file-10.bin'])
    const folder = wrapper.findAll('[role="treeitem"]')[1]!
    expect(folder.attributes('aria-expanded')).toBe('false')
    expect(folder.attributes('aria-level')).toBe('1')
  })

  it('loads a folder the first time it is opened', async () => {
    const { wrapper, loadChildren } = await mountTree()

    await wrapper.findAll('[role="treeitem"]')[1]!.trigger('click')
    await flushPromises()

    expect(loadChildren).toHaveBeenCalledWith('/p/2026')
    expect(names(wrapper)).toEqual(['2025', '2026', 'a.jpg', 'b.jpg', 'file-2.bin', 'file-10.bin'])
    const folder = wrapper.findAll('[role="treeitem"]')[1]!
    expect(folder.attributes('aria-expanded')).toBe('true')
    expect(wrapper.findAll('[role="treeitem"]')[2]!.attributes('aria-level')).toBe('2')
  })

  it('selects with Space and reports it as aria-selected', async () => {
    const { wrapper } = await mountTree()

    await wrapper.findAll('[role="treeitem"]')[2]!.trigger('keydown', { key: ' ' })
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([['/p/file-2.bin']])

    await wrapper.setProps({ modelValue: ['/p/file-2.bin'] })
    expect(wrapper.findAll('[role="treeitem"]')[2]!.attributes('aria-selected')).toBe('true')
  })

  it('opens a folder with Enter instead of selecting it', async () => {
    const { wrapper, loadChildren } = await mountTree()

    await wrapper.findAll('[role="treeitem"]')[1]!.trigger('keydown', { key: 'Enter' })
    await flushPromises()

    expect(loadChildren).toHaveBeenCalledWith('/p/2026')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('treats everything inside a selected folder as selected', async () => {
    const { wrapper } = await mountTree({ modelValue: ['/p/2026'] })
    await wrapper.findAll('[role="treeitem"]')[1]!.trigger('click')
    await flushPromises()

    const child = wrapper.findAll('[role="treeitem"]')[2]!
    expect(child.attributes('aria-selected')).toBe('true')
    expect(child.find('input[type="checkbox"]').attributes('disabled')).toBeDefined()
  })

  it('replaces selected children when their folder is selected', async () => {
    const { wrapper } = await mountTree({ modelValue: ['/p/2026/a.jpg', '/p/file-2.bin'] })

    await wrapper.findAll('[role="treeitem"]')[1]!.find('input[type="checkbox"]').setValue(true)
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([['/p/file-2.bin', '/p/2026']])
  })

  it('filters what is loaded by name', async () => {
    const { wrapper } = await mountTree({ filter: 'FILE-1' })
    expect(names(wrapper)).toEqual(['file-10.bin'])

    await wrapper.setProps({ filter: 'nothing-like-this' })
    expect(wrapper.find('[role="tree"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Nothing listed matches "nothing-like-this"')
  })

  it('keeps a folder whose loaded contents match the filter', async () => {
    const { wrapper } = await mountTree()
    await wrapper.findAll('[role="treeitem"]')[1]!.trigger('click')
    await flushPromises()

    await wrapper.setProps({ filter: 'a.jpg' })
    expect(names(wrapper)).toEqual(['2026', 'a.jpg'])
  })

  it('offers download and open on rows when asked', async () => {
    const { wrapper } = await mountTree({ downloadable: true, openable: true })

    await wrapper.find('button[aria-label="Open 2026"]').trigger('click')
    expect(wrapper.emitted('open')?.[0]?.[0]).toMatchObject({ path: '/p/2026' })

    await wrapper.find('button[aria-label="Download file-2.bin"]').trigger('click')
    expect(wrapper.emitted('download')?.[0]?.[0]).toMatchObject({ path: '/p/file-2.bin' })
    expect(wrapper.find('button[aria-label="Open file-2.bin"]').exists()).toBe(false)
  })

  it('offers the versions of a file, not of a folder', async () => {
    const { wrapper } = await mountTree({ versioned: true })

    await wrapper.find('button[aria-label="Versions of file-2.bin"]').trigger('click')
    expect(wrapper.emitted('versions')?.[0]?.[0]).toMatchObject({ path: '/p/file-2.bin' })
    expect(wrapper.find('button[aria-label="Versions of 2026"]').exists()).toBe(false)
  })
})
