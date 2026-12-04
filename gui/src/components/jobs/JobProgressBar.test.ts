import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import JobProgressBar from './JobProgressBar.vue'
import type { JobProgress } from '@/types'

const progress = (over: Partial<JobProgress> = {}): JobProgress => ({
    percent_done: 1, bytes_done: 64, total_bytes: 64, files_done: 1, total_files: 1, seconds_elapsed: 5,
    updated_at: '2026-12-03T02:53:04Z', ...over,
})

async function render(p: JobProgress) {
    const { wrapper } = await mountPage(JobProgressBar, { props: { progress: p } })
    return wrapper
}

describe('JobProgressBar', () => {
    it('says Finishing with no share and no time once everything is read', async () => {
        const w = await render(progress())
        expect(w.text()).toContain('Finishing')
        expect(w.text()).not.toContain('100%')
        expect(w.text()).not.toContain('left')
    })

    it('adds the estimated time left of a throttled upload', async () => {
        const w = await render(progress({
            upload_estimate: { limit_bytes_per_second: 1024, total_bytes: 8192, bytes_done: 2048, seconds_remaining: 6 },
        }))
        expect(w.text()).toContain('Finishing')
        expect(w.text()).toContain('about 6s left (est.)')
        expect(w.text()).not.toContain('100%')
    })

    it('adds the upload backlog to the time left while a throttled backup reads', async () => {
        const w = await render(progress({
            percent_done: 0.5, bytes_done: 32, seconds_remaining: 10,
            upload_estimate: { limit_bytes_per_second: 1024, total_bytes: 8192, bytes_done: 2048, seconds_remaining: 6 },
        }))
        expect(w.text()).toContain('50%')
        expect(w.text()).toContain('about 16s left (est.)')
    })
})
