import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import RunningJobsIndicator from './RunningJobsIndicator.vue'

const { api, live } = vi.hoisted(() => ({
    api: vi.fn(),
    live: { refresh: null as null | (() => unknown) },
}))
vi.mock('@/services/api', () => ({ api }))
vi.mock('@/composables/useLiveRefresh', () => ({
    useLiveRefresh: (_concerns: unknown, refresh: () => unknown) => {
        live.refresh = refresh
    },
}))
vi.mock('@/services/websocket', () => ({
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    wsClient: { subscribe: () => () => {} },
}))

const running = (n: number) => ({
    data: {
        items: Array.from({ length: Math.min(n, 5) }, (_, i) => ({
            id: `job-${i}`, policy_name: `Policy ${i}`, agent_name: 'web-01', type: 'backup', status: 'running',
            started_at: '2026-12-03T02:52:00Z', ended_at: null,
            progress: { percent_done: 0.42, bytes_done: 0, total_bytes: 0, files_done: 0, total_files: 0, seconds_elapsed: 0, updated_at: '2026-12-03T02:53:00Z' },
        })),
        total: n,
    },
})

describe('RunningJobsIndicator', () => {
    beforeEach(() => {
        api.mockReset()
        live.refresh = null
    })

    it('is hidden while nothing runs', async () => {
        api.mockResolvedValueOnce(running(0))
        const { wrapper } = await mountPage(RunningJobsIndicator)
        expect(api).toHaveBeenCalledWith('/api/v1/jobs?status=running&limit=5')
        expect(wrapper.find('[data-testid="running-jobs"]').exists()).toBe(false)
    })

    it('counts the running jobs and lists them with their progress', async () => {
        api.mockResolvedValueOnce(running(7))
        const { wrapper } = await mountPage(RunningJobsIndicator)
        const trigger = wrapper.get('[data-testid="running-jobs"]')
        expect(trigger.text()).toBe('7 running')
        expect(trigger.attributes('aria-label')).toBe('7 jobs running, show them')

        await trigger.trigger('click')
        await flushPromises()
        const body = wrapper.text()
        expect(body).toContain('Running jobs')
        expect(body).toContain('Policy 0')
        expect(body).toContain('42%')
        expect(body).toContain('and 2 more')
        expect(body).toContain('View all running jobs')
    })

    it('refreshes when jobs change', async () => {
        api.mockResolvedValueOnce(running(1))
        const { wrapper } = await mountPage(RunningJobsIndicator)
        expect(wrapper.get('[data-testid="running-jobs"]').text()).toBe('1 running')
        api.mockResolvedValueOnce(running(0))
        await live.refresh!()
        await flushPromises()
        expect(wrapper.find('[data-testid="running-jobs"]').exists()).toBe(false)
    })
})
