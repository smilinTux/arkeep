import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { Snapshot, User } from '@/types'
import SnapshotPin from './SnapshotPin.vue'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({ api, apiErrorMessage: (e: Error) => e.message }))

const plain = { id: 's1', pin: null } as unknown as Snapshot
const pinned = { id: 's1', pin: { at: '2026-12-29T10:00:00Z', by: 'Ada', note: 'before the upgrade' } } as unknown as Snapshot

function mountAs(role: 'admin' | 'user', snapshot: Snapshot) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', role } as User
  return mountPage(SnapshotPin, { pinia, props: { snapshot } })
}

describe('SnapshotPin', () => {
  beforeEach(() => api.mockReset())

  it('shows everyone who pinned it and why, and only an admin the buttons', async () => {
    const { wrapper } = await mountAs('user', pinned)
    expect(wrapper.text()).toContain('before the upgrade')
    expect(wrapper.text()).toContain('Ada')
    expect(wrapper.find('button').exists()).toBe(false)
    expect((await mountAs('user', plain)).wrapper.find('[data-testid=snapshot-pin]').exists()).toBe(false)
    const deleted = { ...plain, destination_deleted: true }
    expect((await mountAs('admin', deleted)).wrapper.find('[data-testid=snapshot-pin]').exists()).toBe(false)
  })

  it('pins with a note, and says why when the server refuses', async () => {
    const { wrapper } = await mountAs('admin', plain)
    await wrapper.get('button').trigger('click')
    await wrapper.get('#pin-note').setValue('before the upgrade')
    api.mockRejectedValueOnce(new Error('a retention sweep is running'))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe('a retention sweep is running')

    api.mockResolvedValueOnce({ data: pinned })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api).toHaveBeenLastCalledWith('/api/v1/snapshots/s1/pin', { method: 'PUT', body: { note: 'before the upgrade' } })
    expect(wrapper.emitted('changed')).toEqual([[pinned]])
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('changes the note and unpins', async () => {
    const { wrapper } = await mountAs('admin', pinned)
    await wrapper.get('button').trigger('click')
    expect(wrapper.get<HTMLInputElement>('#pin-note').element.value).toBe('before the upgrade')
    await wrapper.findAll('button').find((b) => b.text() === 'Cancel')!.trigger('click')

    api.mockResolvedValueOnce({ data: plain })
    await wrapper.get('[data-testid=unpin]').trigger('click')
    await flushPromises()
    expect(api).toHaveBeenLastCalledWith('/api/v1/snapshots/s1/pin', { method: 'DELETE' })
    expect(wrapper.emitted('changed')).toEqual([[plain]])
  })
})
