import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage, settle } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'
import JobsPage from './JobsPage.vue'

const { api, list, live } = vi.hoisted(() => ({
  api: vi.fn(),
  // list answers the job list requests; the counts and names have their own.
  list: vi.fn(),
  live: { refresh: null as null | ((o: { quiet?: boolean }) => unknown) },
}))
// The job rows follow live progress on the shared socket: keep it closed.
vi.mock('@/services/websocket', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/websocket')>()),
  wsClient: { subscribe: () => () => {}, onReconnect: () => () => {} },
}))
vi.mock('@/services/api', () => ({
  api,
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))
// The live refresh is captured: tests run it by hand, as a change event would.
vi.mock('@/composables/useLiveRefresh', () => ({
  useLiveRefresh: (_concerns: unknown, refresh: (o: { quiet?: boolean }) => unknown) => {
    live.refresh = refresh
  },
}))

function jobsResponse(name: string) {
  return {
    data: {
      items: [{ id: name, policy_name: name, status: 'succeeded', type: 'backup', created_at: '2026-01-01T00:00:00Z' }],
      total: 120,
    },
  }
}

describe('JobsPage', () => {
  beforeEach(() => {
    list.mockReset()
    api.mockReset().mockImplementation((url: string) => {
      if (url.startsWith('/api/v1/jobs/counts')) {
        return Promise.resolve({ data: { status: { succeeded: 110, failed: 3, running: 1 }, type: { backup: 112, check: 2 } } })
      }
      if (url.startsWith('/api/v1/jobs?')) return list(url)
      return Promise.resolve({ data: { name: `name of ${url.split('/').pop()}` } })
    })
    live.refresh = null
  })

  it('ignores a live refresh that answers after the page the user moved to', async () => {
    list.mockResolvedValueOnce(jobsResponse('page-1'))
    const { wrapper } = await mountPage(JobsPage, { path: '/jobs' })
    expect(wrapper.text()).toContain('page-1')

    // A live refresh of page 1 is still running when the user moves to page 2.
    let answerLive!: (v: unknown) => void
    list.mockReturnValueOnce(new Promise((resolve) => { answerLive = resolve }))
    void live.refresh!({ quiet: true })
    list.mockResolvedValueOnce(jobsResponse('page-2'))
    await wrapper.findAll('button').find((b) => b.text() === 'Next')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('page-2')

    answerLive(jobsResponse('stale-page-1'))
    await flushPromises()
    expect(wrapper.text()).toContain('page-2')
    expect(wrapper.text()).not.toContain('stale-page-1')
  })

  it('names and filters restore tests', async () => {
    list.mockResolvedValue({ data: { items: [{ id: 'j1', policy_name: 'web', status: 'succeeded', type: 'restore_test', created_at: '2026-01-01T00:00:00Z' }], total: 1 } })
    const { wrapper } = await mountPage(JobsPage, { path: '/jobs' })
    expect(wrapper.get('tbody').text()).toContain('Restore test')

    wrapper.findAllComponents({ name: 'Select' }).find((s) => s.find('[data-testid="type-filter"]').exists())!.vm.$emit('update:modelValue', 'restore_test')
    await settle()
    expect(list.mock.lastCall![0]).toContain('type=restore_test')
  })

  it('keeps an earlier answer when a later request fails', async () => {
    list.mockResolvedValueOnce(jobsResponse('first'))
    const { wrapper } = await mountPage(JobsPage, { path: '/jobs' })

    let answerFirst!: (v: unknown) => void
    list.mockReturnValueOnce(new Promise((resolve) => { answerFirst = resolve }))
    void live.refresh!({ quiet: true })
    list.mockRejectedValueOnce(new Error('down'))
    void live.refresh!({ quiet: true })
    await flushPromises()
    answerFirst(jobsResponse('second'))
    await flushPromises()

    expect(wrapper.text()).toContain('second')
    expect(wrapper.text()).not.toContain('Failed to load jobs.')
  })

  describe('filters', () => {
    // sent returns the query of the last request to path.
    function sent(path: string): URLSearchParams {
      const call = api.mock.calls.map(([url]) => url as string).filter((u) => u.startsWith(path + '?')).at(-1)!
      return new URLSearchParams(call.slice(call.indexOf('?') + 1))
    }

    it('reads every filter from the URL and sends it with the list and the counts', async () => {
      list.mockResolvedValue(jobsResponse('one'))
      const { wrapper } = await mountPage(JobsPage, {
        path: '/jobs?status=failed&type=backup&agent_id=a1&policy_id=p1&destination_id=d1&from=2026-03-01&to=2026-03-10',
      })

      for (const path of ['/api/v1/jobs', '/api/v1/jobs/counts']) {
        const q = sent(path)
        expect(Object.fromEntries(['status', 'type', 'agent_id', 'policy_id', 'destination_id'].map((k) => [k, q.get(k)])))
          .toEqual({ status: 'failed', type: 'backup', agent_id: 'a1', policy_id: 'p1', destination_id: 'd1' })
        expect(new Date(q.get('from')!).getTime()).toBe(new Date(2026, 2, 1).getTime())
        expect(new Date(q.get('to')!).getTime()).toBe(new Date(2026, 2, 11).getTime())
      }
      expect(wrapper.find('[data-testid="date-range-trigger"]').text()).toContain('Mar')
      expect(api).toHaveBeenCalledWith('/api/v1/agents/a1')
      expect(api).toHaveBeenCalledWith('/api/v1/policies/p1')
      expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1')
    })

    it('shows the count of each status and offers only the statuses some job has', async () => {
      list.mockResolvedValue(jobsResponse('one'))
      const { wrapper } = await mountPage(JobsPage, { path: '/jobs' })

      expect(wrapper.find('[data-testid="status-filter-all"]').text()).toBe('All 114')
      expect(wrapper.find('[data-testid="status-filter-failed"]').text()).toBe('Failed 3')
      expect(wrapper.find('[data-testid="status-filter-cancelled"]').exists()).toBe(false)
    })

    it('filters by a status, back to page 1, and keeps it in the URL', async () => {
      list.mockResolvedValue(jobsResponse('one'))
      const { wrapper, router } = await mountPage(JobsPage, { path: '/jobs?page=2' })

      await wrapper.find('[data-testid="status-filter-failed"]').trigger('click')
      await flushPromises()

      expect(sent('/api/v1/jobs').get('status')).toBe('failed')
      expect(sent('/api/v1/jobs').get('offset')).toBe('0')
      expect(router.currentRoute.value.query).toEqual({ status: 'failed' })
      expect(wrapper.find('[data-testid="status-filter-failed"]').attributes('aria-pressed')).toBe('true')
    })

    it('clears every filter at once', async () => {
      list.mockResolvedValue({ data: { items: [], total: 0 } })
      const { wrapper, router } = await mountPage(JobsPage, { path: '/jobs?status=failed&from=2026-03-01&to=2026-03-10' })
      expect(wrapper.text()).toContain('No jobs match these filters')

      await wrapper.find('[data-testid="clear-filters"]').trigger('click')
      await flushPromises()

      expect(router.currentRoute.value.query).toEqual({})
      expect(sent('/api/v1/jobs').has('from')).toBe(false)
      expect(wrapper.find('[data-testid="clear-filters"]').exists()).toBe(false)
    })

    it('takes the filters of a link followed while the page is open', async () => {
      list.mockResolvedValue(jobsResponse('one'))
      const { wrapper, router } = await mountPage(JobsPage, { path: '/jobs' })

      await router.replace('/jobs?type=check&agent_id=a2')
      await flushPromises()

      expect(sent('/api/v1/jobs').get('type')).toBe('check')
      expect(sent('/api/v1/jobs').get('agent_id')).toBe('a2')
      expect(api).toHaveBeenCalledWith('/api/v1/agents/a2')
      expect(wrapper.find('[data-testid="clear-filters"]').exists()).toBe(true)
    })

    it('shows a partial job as Partial, with how many destinations failed', async () => {
      list.mockResolvedValue({
        data: {
          items: [{
            id: 'j1', policy_name: 'web', status: 'failed', type: 'backup', created_at: '2026-01-01T00:00:00Z',
            partial: true, destination_results: { total: 2, succeeded: 1, failed: 1 },
          }],
          total: 1,
        },
      })
      const { wrapper } = await mountPage(JobsPage, { path: '/jobs' })
      const badge = wrapper.get('[data-testid="list-table"] [data-status="warning"]')
      expect(badge.text()).toBe('Partial')
      expect(badge.attributes('title')).toBe('1 of 2 destinations failed')
      expect(wrapper.get('[data-testid="partial-summary"]').text()).toBe('1 of 2 destinations failed')
    })

    it('lists the jobs of the calendar day in the URL, until the day is cleared', async () => {
      list.mockResolvedValue(jobsResponse('day'))
      const { wrapper, router } = await mountPage(JobsPage, { path: '/jobs?day=2026-11-21&type=backup&policy_id=p1' })
      for (const path of ['/api/v1/jobs', '/api/v1/jobs/counts']) {
        expect(sent(path).get('day')).toBe('2026-11-21')
        expect(sent(path).get('type')).toBe('backup')
        expect(sent(path).get('policy_id')).toBe('p1')
      }
      const chip = wrapper.get('[data-testid="day-filter"]')
      expect(chip.text()).toBe('Sat, Nov 21')

      await chip.trigger('click')
      await flushPromises()

      expect(sent('/api/v1/jobs').has('day')).toBe(false)
      expect(sent('/api/v1/jobs').get('policy_id')).toBe('p1')
      expect(router.currentRoute.value.query.day).toBeUndefined()
      expect(wrapper.find('[data-testid="day-filter"]').exists()).toBe(false)
    })

    it('ignores a day that is not a date', async () => {
      list.mockResolvedValue(jobsResponse('any'))
      const { wrapper } = await mountPage(JobsPage, { path: '/jobs?day=yesterday' })
      expect(sent('/api/v1/jobs').has('day')).toBe(false)
      expect(wrapper.find('[data-testid="day-filter"]').exists()).toBe(false)
    })
  })

  it('cancels the checked jobs that have not ended, after confirming', async () => {
    const items = [
      { id: 'run', policy_name: 'home', status: 'running', type: 'backup', created_at: '2026-01-01T00:00:00Z' },
      { id: 'wait', policy_name: 'nas', status: 'waiting', type: 'backup', created_at: '2026-01-01T00:00:00Z' },
      { id: 'done', policy_name: 'old', status: 'succeeded', type: 'backup', created_at: '2026-01-01T00:00:00Z' },
    ]
    list.mockResolvedValue({ data: { items, total: 3 } })
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
    const { wrapper } = await mountPage(JobsPage, { path: '/jobs', pinia })

    // A job that already ended has no checkbox: it cannot be cancelled.
    expect(wrapper.findAll('[data-testid="select-row"]')).toHaveLength(2)
    await wrapper.get('[data-testid="select-all"]').trigger('click')
    await settle()
    await wrapper.get('[data-testid="bulk-cancel"]').trigger('click')
    await settle()
    expect(api).not.toHaveBeenCalledWith('/api/v1/jobs/run/cancel', expect.anything())

    await wrapper.get('[data-testid="confirm-bulk-cancel"]').trigger('click')
    await settle()
    expect(api).toHaveBeenCalledWith('/api/v1/jobs/run/cancel', { method: 'POST' })
    expect(api).toHaveBeenCalledWith('/api/v1/jobs/wait/cancel', { method: 'POST' })
    expect(api).not.toHaveBeenCalledWith('/api/v1/jobs/done/cancel', expect.anything())
    expect(wrapper.get('[data-testid="bulk-summary"]').text()).toContain('2 succeeded')
  })
})

