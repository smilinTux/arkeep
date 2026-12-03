import { afterEach, describe, expect, it, vi } from 'vitest'
import { FetchError } from 'ofetch'
import { mountPage, settle } from '@/test/mount'
import { MAX_TOASTS, toast, useToast } from '@/composables/useToast'
import Toaster from './Toaster.vue'

function clear() {
  useToast().toasts.value = []
}

describe('Toaster', () => {
  afterEach(() => {
    clear()
    vi.useRealTimers()
  })

  it('shows a success toast with a follow-up link', async () => {
    const { wrapper } = await mountPage(Toaster, { attachTo: document.body })
    toast.success('Backup started for Photo library', { action: { label: 'View job', to: '/jobs/42' } })
    await settle()
    const item = wrapper.get('[data-testid="toast-success"]')
    expect(item.text()).toContain('Backup started for Photo library')
    expect(item.get('a').attributes('href')).toBe('/jobs/42')
  })

  it('explains a known error and keeps the raw text in Details', async () => {
    const { wrapper } = await mountPage(Toaster, { attachTo: document.body })
    const err = Object.assign(new FetchError('x'), {
      status: 409,
      data: { error: { message: 'agent is not connected - ensure the agent is online and try again' } },
    })
    toast.error(err, 'Could not run Photo library')
    await settle()
    const item = wrapper.get('[data-testid="toast-destructive"]')
    expect(item.text()).toContain('Could not run Photo library')
    expect(item.text()).toContain('The agent is offline.')
    expect(item.get('[data-testid="error-details"] pre').text()).toContain('agent is not connected')
  })

  it('shows an unknown server message as the description, without details', async () => {
    const { wrapper } = await mountPage(Toaster, { attachTo: document.body })
    toast.error(Object.assign(new FetchError('x'), { status: 400, data: { error: { message: 'name already in use' } } }), 'Could not save')
    await settle()
    const item = wrapper.get('[data-testid="toast-destructive"]')
    expect(item.text()).toContain('name already in use')
    expect(item.find('[data-testid="error-details"]').exists()).toBe(false)
  })

  it(`keeps at most ${MAX_TOASTS} toasts open`, async () => {
    vi.useFakeTimers()
    for (let i = 0; i < MAX_TOASTS + 2; i++) toast.success(`Done ${i}`)
    vi.advanceTimersByTime(500)
    const { toasts } = useToast()
    expect(toasts.value.map((t) => t.title)).toEqual(['Done 2', 'Done 3', 'Done 4'])
  })

  it('closes a toast from its close button', async () => {
    const { wrapper } = await mountPage(Toaster, { attachTo: document.body })
    toast.success('Saved')
    // waitFor, not one settle: under a loaded test run the toast can take
    // more than one tick to open.
    const close = await vi.waitFor(() => wrapper.get('[data-slot="toast-close"]'))
    await close.trigger('click')
    await vi.waitFor(() => expect(useToast().toasts.value[0]?.open).toBe(false))
  })
})
