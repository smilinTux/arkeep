import { describe, expect, it, vi } from 'vitest'
import { mountPage } from '@/test/mount'
import JobRunStatus from './JobRunStatus.vue'

vi.mock('@/services/websocket', () => ({
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    wsClient: { subscribe: () => () => {} },
}))

const progress = { percent_done: 0.581, bytes_done: 0, total_bytes: 0, files_done: 0, total_files: 0, seconds_elapsed: 0, seconds_remaining: 200, updated_at: '2026-12-03T02:53:00Z' }

describe('JobRunStatus', () => {
    it('shows the progress of a running job under its badge', async () => {
        const { wrapper } = await mountPage(JobRunStatus, { props: { job: { id: 'j', status: 'running', progress } } })
        expect(wrapper.text()).toContain('Running')
        const bar = wrapper.get('[data-testid="job-progress-bar"]')
        expect(bar.text()).toContain('58%')
        expect(bar.text()).toContain('3m 20s left')
        expect(bar.get('[role="progressbar"]').attributes('aria-label')).toBe('58% done')
    })

    it('shows the phase of a check instead of a time left', async () => {
        const { wrapper } = await mountPage(JobRunStatus, {
            props: { job: { id: 'j', status: 'running', progress: { ...progress, phase: 'packs' } } },
        })
        expect(wrapper.get('[data-testid="job-progress-bar"]').text()).toContain('Checking pack files')
    })

    it('shows only the badge for a job without progress or no longer running', async () => {
        for (const job of [{ id: 'j', status: 'running' }, { id: 'j', status: 'succeeded', progress }]) {
            const { wrapper } = await mountPage(JobRunStatus, { props: { job } })
            expect(wrapper.find('[data-testid="job-progress-bar"]').exists()).toBe(false)
        }
    })
})
