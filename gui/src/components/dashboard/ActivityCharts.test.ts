import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import ActivityCharts from './ActivityCharts.vue'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({ api }))
// The unovis charts measure text with SVG APIs jsdom lacks: the module is
// replaced (its components are all named "index", so stubs by name fail).
vi.mock('@unovis/vue', () => {
  const chart = { render: () => null }
  return {
    VisXYContainer: chart, VisAxis: chart, VisStackedBar: chart, VisLine: chart,
    VisScatter: chart, VisPlotline: chart, VisCrosshair: chart, VisTooltip: chart,
  }
})

// answer builds an activity answer of n days (the previous period first),
// each day with succeeded and failed jobs and bytes added.
function answer(n: number, day: (i: number) => { succeeded: number; failed: number; bytes: number }) {
  const dates = Array.from({ length: n }, (_, i) => `2026-01-${String(i + 1).padStart(2, '0')}`)
  return {
    data: {
      days: n,
      job_activity: dates.map((date, i) => ({ date, succeeded: day(i).succeeded, failed: day(i).failed })),
      size_activity: dates.map((date, i) => ({ date, size_bytes: day(i).bytes })),
    },
  }
}

async function mountCharts() {
  const { wrapper } = await mountPage(ActivityCharts)
  await (wrapper.vm as unknown as { refresh: () => Promise<void> }).refresh()
  await flushPromises()
  return wrapper
}

describe('ActivityCharts', () => {
  beforeEach(() => {
    api.mockReset()
    localStorage.clear()
  })

  it('shows the totals of the range and the change of the success rate', async () => {
    // Previous 7 days: 1 of 2 jobs succeeded each day (50%); last 7 days: 3 of 4 (75%).
    api.mockResolvedValue(answer(14, (i) => (i < 7
      ? { succeeded: 1, failed: 1, bytes: 0 }
      : { succeeded: 3, failed: 1, bytes: 1024 ** 2 })))
    const wrapper = await mountCharts()

    expect(api).toHaveBeenCalledWith('/api/v1/dashboard/activity?days=14')
    const outcomes = wrapper.get('[data-testid="chart-outcomes"]').text()
    expect(outcomes).toContain('28')
    expect(outcomes).toContain('21 succeeded')
    expect(outcomes).toContain('7 failed')
    expect(wrapper.get('[data-testid="chart-rate"]').text()).toContain('75%')
    expect(wrapper.get('[data-testid="rate-trend"]').text()).toBe('Up 25 points on the previous 7 days')
    expect(wrapper.get('[data-testid="chart-size"]').text()).toContain('7 MB')
    expect(wrapper.get('[data-testid="chart-size"]').text()).toContain('About 1 MB a day')
  })

  it('describes each chart for screen readers and lists every day in a table', async () => {
    api.mockResolvedValue(answer(14, () => ({ succeeded: 2, failed: 0, bytes: 10 })))
    const wrapper = await mountCharts()

    const labels = wrapper.findAll('[role="img"]').map((el) => el.attributes('aria-label'))
    expect(labels).toEqual([
      'Job outcomes over the last 7 days: 14 succeeded, 0 failed.',
      'Success rate over the last 7 days: 100%.',
      'Data added over the last 7 days: 70 B in total.',
    ])
    expect(wrapper.findAll('table.sr-only tbody tr')).toHaveLength(7)
  })

  it('shows empty states instead of empty axes when nothing finished', async () => {
    api.mockResolvedValue(answer(14, () => ({ succeeded: 0, failed: 0, bytes: 0 })))
    const wrapper = await mountCharts()

    expect(wrapper.findAll('[data-testid="chart-empty"]')).toHaveLength(3)
    expect(wrapper.text()).toContain('No finished jobs in the last 7 days')
    expect(wrapper.text()).toContain('No data added in the last 7 days')
    expect(wrapper.find('[role="img"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="rate-trend"]').exists()).toBe(false)
  })

  it('shows skeletons until the first answer', async () => {
    api.mockReturnValue(new Promise(() => {}))
    const { wrapper } = await mountPage(ActivityCharts)
    void (wrapper.vm as unknown as { refresh: () => Promise<void> }).refresh()
    await flushPromises()
    expect(wrapper.findAll('[data-testid="chart-skeleton"]')).toHaveLength(3)
  })

  it('fetches the new range when another is picked, and remembers it', async () => {
    api.mockResolvedValue(answer(14, () => ({ succeeded: 1, failed: 0, bytes: 1 })))
    const wrapper = await mountCharts()

    api.mockResolvedValue(answer(60, () => ({ succeeded: 1, failed: 0, bytes: 1 })))
    const option = wrapper.findAll('[data-slot="toggle-group-item"]').find((b) => b.text() === '30 days')!
    await option.trigger('click')
    await flushPromises()

    expect(api).toHaveBeenLastCalledWith('/api/v1/dashboard/activity?days=60')
    expect(option.attributes('data-state')).toBe('on')
    expect(localStorage.getItem('arkeep:dashboard-activity-range')).toBe('30')
    expect(wrapper.get('[data-testid="chart-outcomes"]').text()).toContain('30')
  })

  it('says when the activity cannot be loaded, and retries', async () => {
    api.mockRejectedValueOnce(new Error('offline'))
    const wrapper = await mountCharts()
    expect(wrapper.get('[role="alert"]').text()).toContain('Could not load the activity.')

    api.mockResolvedValue(answer(14, () => ({ succeeded: 1, failed: 0, bytes: 0 })))
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })
})

describe('ActivityCharts with partial successes', () => {
  beforeEach(() => {
    api.mockReset()
    localStorage.clear()
  })

  it('shows partial successes as their own series, counted as failures in the rate', async () => {
    const res = answer(14, () => ({ succeeded: 2, failed: 2, bytes: 0 }))
    for (const d of res.data.job_activity) Object.assign(d, { partial: 1 })
    api.mockResolvedValue(res)
    const wrapper = await mountCharts()

    const outcomes = wrapper.get('[data-testid="chart-outcomes"]')
    expect(outcomes.text()).toContain('14 succeeded')
    expect(outcomes.text()).toContain('7 partial')
    expect(outcomes.text()).toContain('7 failed')
    expect(outcomes.findAll('li').map((li) => li.text())).toEqual(['Succeeded', 'Partial', 'Failed'])
    expect(wrapper.get('[data-testid="chart-rate"]').text()).toContain('50%')
    expect(wrapper.get('[role="img"]').attributes('aria-label'))
      .toBe('Job outcomes over the last 7 days: 14 succeeded, 7 partly succeeded, 7 failed.')
  })

  it('leaves the partial series out when there is none', async () => {
    api.mockResolvedValue(answer(14, () => ({ succeeded: 1, failed: 1, bytes: 0 })))
    const wrapper = await mountCharts()
    expect(wrapper.get('[data-testid="chart-outcomes"]').findAll('li').map((li) => li.text())).toEqual(['Succeeded', 'Failed'])
  })
})
