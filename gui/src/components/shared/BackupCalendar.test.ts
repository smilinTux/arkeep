import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import { calendarFetchDays, utcToday } from '@/lib/calendar'
import BackupCalendar from './BackupCalendar.vue'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({ api }))

// answer builds the server's answer ending today: a success every day, a
// failure three days ago, a partial yesterday and today a missed run.
function answer() {
  const n = calendarFetchDays()
  const today = Date.parse(`${utcToday()}T00:00:00Z`)
  const items = Array.from({ length: n }, (_, i) => {
    const ago = n - 1 - i
    return {
      date: new Date(today - ago * 86400_000).toISOString().slice(0, 10),
      succeeded: ago === 0 ? 0 : 1,
      failed: ago === 3 || ago === 1 ? 1 : 0,
      partial: ago === 1 ? 1 : 0,
      running: 0,
      missed: ago === 0 ? 1 : 0,
      bytes: 1024 * (ago + 1),
    }
  })
  return { data: { days: n, since: items[10]!.date + 'T08:00:00Z', items } }
}

async function mountCalendar(props: Record<string, unknown> = {}) {
  api.mockResolvedValue(answer())
  const result = await mountPage(BackupCalendar, { props, attachTo: document.body })
  await flushPromises()
  return result
}

describe('BackupCalendar', () => {
  beforeEach(() => {
    api.mockReset()
    localStorage.clear()
  })

  it('asks for whole weeks of its scope', async () => {
    await mountCalendar({ policyId: 'p1' })
    expect(api).toHaveBeenCalledWith(`/api/v1/dashboard/calendar?days=${calendarFetchDays()}&policy_id=p1`)
  })

  it('colours each day by its worst outcome and dims days before the start', async () => {
    const { wrapper } = await mountCalendar()
    const cells = wrapper.findAll('[data-testid="calendar-grid"] button')
    expect(cells).toHaveLength(calendarFetchDays())
    const outcomes = cells.map((c) => c.attributes('data-outcome'))
    expect(outcomes.slice(0, 10).every((o) => o === 'before')).toBe(true)
    // Today only missed a run: not a day with backups.
    expect(outcomes.slice(-4)).toEqual(['failed', 'ok', 'partial', 'missed'])
    expect(cells.at(-1)!.attributes('aria-current')).toBe('date')
    expect(wrapper.get('[data-testid="calendar-summary"]').text())
      .toBe(`${calendarFetchDays() - 11} days with backups · 1 with failures · 1 partly failed · 1 missed`)
  })

  it('shows the details of a day on hover and opens its jobs on click', async () => {
    const { wrapper, router } = await mountCalendar({ agentId: 'a1' })
    const yesterday = wrapper.findAll('[data-testid="calendar-grid"] button').at(-2)!
    await yesterday.trigger('mouseenter')
    expect(wrapper.get('[data-testid="calendar-detail"]').text()).toMatch(/: 1 succeeded, 1 partial, 2 KB added$/)
    await yesterday.trigger('click')
    expect(router.push).toHaveBeenCalledWith({
      path: '/jobs',
      query: { day: yesterday.attributes('data-date'), type: 'backup', agent_id: 'a1' },
    })
    wrapper.unmount()
  })

  it('moves between days with the arrow keys, one tab stop for the grid', async () => {
    const { wrapper } = await mountCalendar()
    const cells = () => wrapper.findAll('[data-testid="calendar-grid"] button')
    const last = cells().length - 1
    expect(cells().filter((c) => c.attributes('tabindex') === '0').map((c) => Number(c.attributes('data-index')))).toEqual([last])
    await cells()[last]!.trigger('keydown', { key: 'ArrowLeft' })
    await flushPromises()
    expect(document.activeElement?.getAttribute('data-index')).toBe(String(last - 7))
    await cells()[last - 7]!.trigger('keydown', { key: 'ArrowUp' })
    await flushPromises()
    expect(document.activeElement?.getAttribute('data-index')).toBe(String(last - 8))
    await cells()[last - 8]!.trigger('keydown', { key: 'Home' })
    await flushPromises()
    expect(document.activeElement?.getAttribute('data-index')).toBe('0')
    wrapper.unmount()
  })

  it('switches to the data added view and remembers it', async () => {
    const { wrapper } = await mountCalendar()
    expect(wrapper.text()).toContain('Succeeded')
    const dataItem = wrapper.findAll('button').find((b) => b.text() === 'Data added')!
    await dataItem.trigger('click')
    expect(wrapper.text()).toContain('Less')
    expect(localStorage.getItem('arkeep:backup-calendar-mode')).toBe('data')
    wrapper.unmount()
  })

  it('offers a retry when it cannot load', async () => {
    api.mockRejectedValue(new Error('down'))
    const { wrapper } = await mountPage(BackupCalendar)
    await flushPromises()
    expect(wrapper.text()).toContain('Could not load the backup calendar.')
    api.mockResolvedValue(answer())
    await wrapper.findAll('button').find((b) => b.text().includes('Try again'))!.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="calendar-grid"] button').length).toBe(calendarFetchDays())
  })
})
