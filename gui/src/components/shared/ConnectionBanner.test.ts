import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { i18n } from '@/i18n'
import { liveUpdatesUnavailable } from '@/services/websocket'
import ConnectionBanner from './ConnectionBanner.vue'

function render() {
  return mount(ConnectionBanner, { global: { plugins: [i18n] } })
}

describe('ConnectionBanner', () => {
  afterEach(() => {
    liveUpdatesUnavailable.value = false
    vi.restoreAllMocks()
  })

  it('shows nothing while connected', () => {
    expect(render().find('[data-testid="connection-banner"]').exists()).toBe(false)
  })

  it('says when live updates are paused', async () => {
    const w = render()
    liveUpdatesUnavailable.value = true
    await nextTick()
    expect(w.get('[data-testid="connection-banner"]').attributes('data-state')).toBe('live')
    expect(w.text()).toContain('Live updates are paused')
  })

  it('says when the browser is offline', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    expect(render().get('[data-testid="connection-banner"]').attributes('data-state')).toBe('offline')
  })
})
