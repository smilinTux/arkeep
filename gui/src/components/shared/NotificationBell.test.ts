import { describe, expect, it, vi } from 'vitest'
import { config } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import NotificationBell from './NotificationBell.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(async () => ({
    data: {
      items: [
        { id: 'n1', type: 'restore_test_incomplete', title: 'Restore test incomplete', body: 'web-01', read_at: null, created_at: '2026-12-27T05:00:00Z' },
      ],
      total: 1,
    },
  })),
}))
vi.mock('@/services/websocket', () => ({ useWebSocket: vi.fn() }))

describe('NotificationBell', () => {
  it('marks an incomplete restore test as a warning', async () => {
    config.global.renderStubDefaultSlot = true
    const { wrapper } = await mountPage(NotificationBell, {
      stubs: { DropdownMenu: true, DropdownMenuTrigger: true, DropdownMenuContent: true },
    })
    config.global.renderStubDefaultSlot = false

    expect(wrapper.text()).toContain('Restore test incomplete')
    expect(wrapper.find('.lucide-triangle-alert.text-status-warning, .text-status-warning .lucide-triangle-alert').exists()).toBe(true)
  })
})
