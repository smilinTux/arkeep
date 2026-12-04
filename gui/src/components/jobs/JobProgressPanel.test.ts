import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import JobProgressPanel from './JobProgressPanel.vue'
import type { Job, JobDestination, JobProgress } from '@/types'

const dest = (id: string, name: string, status: string, extra: Partial<JobDestination> = {}): JobDestination => ({
    id: `jd-${id}`, destination_id: id, destination_name: name, status, snapshot_id: '', size_bytes: 0,
    started_at: null, ended_at: null, error: '', ...extra,
} as JobDestination)

const job = (over: Partial<Job> = {}): Job => ({
    id: 'job-1', policy_id: 'p', policy_name: 'Photo library', agent_id: 'a', agent_name: 'nas-01',
    type: 'backup', status: 'running', error: '', started_at: '2026-12-03T02:52:00Z', ended_at: null,
    created_at: '2026-12-03T02:52:00Z', ...over,
})

const progress = (over: Partial<JobProgress> = {}): JobProgress => ({
    destination_id: 'usb', percent_done: 0.58, bytes_done: 2_576_980_378, total_bytes: 4_509_715_660,
    files_done: 123, total_files: 127, seconds_elapsed: 60, seconds_remaining: 45,
    updated_at: '2026-12-03T02:53:04Z', ...over,
})

async function render(props: InstanceType<typeof JobProgressPanel>['$props']) {
    const { wrapper } = await mountPage(JobProgressPanel, { props: props as unknown as Record<string, unknown> })
    return wrapper
}

describe('JobProgressPanel', () => {
    it('shows the destination being written with its figures, and the next one waiting', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB rotation disk', 'pending'), dest('nas', 'Primary NAS', 'pending')] }),
            progress: progress(),
            currentFiles: ['/srv/photos/video/clip-4.mov'],
            rate: 43_000_000,
        })
        const rows = w.findAll('li[data-state]')
        expect(rows.map((r) => r.attributes('data-state'))).toEqual(['current', 'next'])

        const current = rows[0]!
        expect(current.attributes('aria-current')).toBe('step')
        expect(current.text()).toContain('USB rotation disk')
        expect(current.text()).toContain('58%')
        expect(current.text()).toContain('41 MB/s')
        expect(current.text()).toContain('2.4 GB of 4.2 GB')
        expect(current.text()).toContain('123 of 127 files')
        expect(current.text()).toContain('about 45s left')
        expect(current.text()).toContain('clip-4.mov')
        expect(current.find('[role="progressbar"]').attributes('aria-label')).toBe('USB rotation disk: 58% done')

        expect(rows[1]!.text()).toContain('Up next')
        expect(w.text()).toContain('0 of 2 destinations done')
    })

    it('shows finished destinations with their result and moves on to the one the progress names', async () => {
        const w = await render({
            job: job({
                destinations: [
                    dest('usb', 'USB rotation disk', 'succeeded', { size_bytes: 1_048_576, started_at: '2026-12-03T02:52:00Z', ended_at: '2026-12-03T02:53:00Z' }),
                    dest('nas', 'Primary NAS', 'pending'),
                ],
            }),
            progress: progress({ destination_id: 'nas', percent_done: 0.1, seconds_remaining: undefined }),
        })
        const rows = w.findAll('li[data-state]')
        expect(rows.map((r) => r.attributes('data-state'))).toEqual(['done', 'current'])
        expect(rows[0]!.text()).toContain('Succeeded')
        expect(rows[0]!.text()).toContain('1 MB added')
        expect(rows[0]!.text()).toContain('1m 0s')
        expect(rows[1]!.text()).toContain('10%')
        expect(w.text()).toContain('1 of 2 destinations done')
    })

    it('does not show the previous destination progress on the next one', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'succeeded'), dest('nas', 'NAS', 'pending')] }),
            progress: progress({ destination_id: 'usb' }),
        })
        const current = w.findAll('li[data-state]')[1]!
        expect(current.attributes('data-state')).toBe('current')
        expect(current.find('[role="progressbar"]').exists()).toBe(false)
        expect(current.text()).toContain('Preparing')
    })

    it('says it is reading while restic reads the files', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress(),
        })
        expect(w.text()).toContain('Reading and deduplicating')
    })

    it('never claims 100% while the upload goes on after everything was read', async () => {
        // An upload limit: restic read all 64 MiB in seconds and keeps
        // uploading, reporting only the bytes it read and a falling read rate.
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({ percent_done: 1, bytes_done: 67_108_864, total_bytes: 67_108_864, files_done: 1, total_files: 1, seconds_remaining: 0 }),
            rate: 174,
        })
        const current = w.get('li[data-state="current"]')
        expect(current.text()).not.toContain('100%')
        expect(current.text()).toContain('Finishing')
        expect(current.get('[data-testid="job-progress-finishing"]').text()).toContain('All 64 MB read')
        expect(current.text()).not.toContain('left')
        expect(current.text()).not.toContain('B/s')
        const bar = current.get('[role="progressbar"]')
        expect(bar.attributes('data-state')).toBe('indeterminate')
        expect(bar.attributes('aria-label')).toBe('USB: finishing, no share known')
    })

    it('shows the upload estimate while a throttled backup still reads', async () => {
        // Half of 64 MiB read, 10 s left of the reading; the agent estimates
        // 24 of 32 MiB sent at the 1 MiB/s limit, 8 s of backlog.
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({
                percent_done: 0.5, bytes_done: 33_554_432, total_bytes: 67_108_864, files_done: 1, total_files: 2, seconds_remaining: 10,
                upload_estimate: { limit_bytes_per_second: 1_048_576, total_bytes: 33_554_432, bytes_done: 25_165_824, seconds_remaining: 8 },
            }),
            rate: 1_048_576,
        })
        const current = w.get('li[data-state="current"]')
        expect(current.text()).toContain('50%')
        expect(current.get('[data-testid="job-progress-upload-sent"]').text())
            .toBe('about 24 MB of the 32 MB read so far sent (estimate from the upload limit)')
        expect(current.get('[data-testid="job-progress-left-estimate"]').text()).toBe('about 18s left (estimate)')

        // Without a limit the row is as restic reports it.
        const plain = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({ percent_done: 0.5, bytes_done: 33_554_432, total_bytes: 67_108_864, files_done: 1, total_files: 2, seconds_remaining: 10 }),
            rate: 1_048_576,
        })
        const row = plain.get('li[data-state="current"]')
        expect(row.find('[data-testid="job-progress-upload-sent"]').exists()).toBe(false)
        expect(row.text()).toContain('about 10s left')
        expect(row.text()).not.toContain('estimate')
    })

    it('shows the estimated upload of a backup with an upload limit, labelled as an estimate', async () => {
        // restic read all 64 MiB; the agent estimates 20 of 60 MiB to upload
        // sent at the 1 MiB/s limit, 40 s left.
        const finished = { percent_done: 1, bytes_done: 67_108_864, total_bytes: 67_108_864, files_done: 1, total_files: 1, seconds_remaining: 0 }
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({
                ...finished,
                upload_estimate: { limit_bytes_per_second: 1_048_576, total_bytes: 62_914_560, bytes_done: 20_971_520, seconds_remaining: 40 },
            }),
            rate: 174,
        })
        const current = w.get('li[data-state="current"]')
        expect(current.get('[data-testid="job-progress-stage"]').text()).toBe('Finishing')
        expect(current.get('[data-testid="job-progress-upload"]').text())
            .toBe('Uploading: about 20 MB of 60 MB sent (estimate from the upload limit)')
        expect(current.get('[data-testid="job-progress-upload-rate"]').text()).toBe('up to 1 MB/s (upload limit)')
        expect(current.text()).toContain('about 40s left (estimate)')
        expect(current.text()).not.toContain('100%')
        expect(current.find('[data-testid="job-progress-finishing"]').exists()).toBe(false)
        // No share on the bar: it went to 99% while reading and must not fall.
        expect(current.get('[role="progressbar"]').attributes('data-state')).toBe('indeterminate')

        // Once the estimate has caught up, nothing more is claimed.
        const caughtUp = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({
                ...finished,
                upload_estimate: { limit_bytes_per_second: 1_048_576, total_bytes: 62_914_560, bytes_done: 62_914_560, seconds_remaining: 0 },
            }),
        })
        const row = caughtUp.get('li[data-state="current"]')
        expect(row.get('[data-testid="job-progress-finishing"]').text()).toContain('All 64 MB read')
        expect(row.text()).not.toContain('left')
        expect(row.text()).not.toContain('B/s')
    })

    it('caps the share at 99% until everything is read', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({ percent_done: 0.9996, bytes_done: 999, total_bytes: 1_000 }),
        })
        expect(w.get('li[data-state="current"]').text()).toContain('99%')
    })

    it('says while restic is still counting the files', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({ total_files: 0, files_done: 0, seconds_remaining: undefined, seconds_elapsed: 0 }),
        })
        expect(w.text()).toContain('Counting files')
        expect(w.text()).not.toContain(' of ')
    })

    it('warns about files restic could not read and names the command source', async () => {
        const w = await render({
            job: job({ destinations: [dest('usb', 'USB', 'pending')] }),
            progress: progress({ source: 'pg-dump' }),
            errorCount: 2,
        })
        expect(w.text()).toContain('Command source pg-dump')
        expect(w.text()).toContain('2 files could not be read so far')
    })

    it('shows a waiting job as not started', async () => {
        const w = await render({
            job: job({ status: 'waiting', destinations: [dest('usb', 'USB', 'pending'), dest('nas', 'NAS', 'pending')] }),
            progress: null,
        })
        const rows = w.findAll('li[data-state]')
        expect(rows.map((r) => r.attributes('data-state'))).toEqual(['next', 'next'])
        expect(w.text()).toContain('Waiting to start')
    })

    it('says that jobs without progress events report none', async () => {
        const w = await render({
            job: job({ type: 'retention', destinations: [dest('usb', 'USB', 'pending')] }),
            progress: null,
        })
        expect(w.text()).toContain('restic reports no progress for this operation')
    })

    it('shows an integrity check as phases', async () => {
        const w = await render({
            job: job({ type: 'check', destinations: [dest('usb', 'USB rotation disk', 'pending')] }),
            progress: progress({ destination_id: undefined, phase: 'packs', percent_done: 0.25 }),
            checkCounts: { done: 3, total: 12, unit: 'packs' },
        })
        const steps = w.findAll('ol li')
        expect(steps).toHaveLength(3)
        expect(steps[1]!.attributes('aria-current')).toBe('step')
        expect(steps[1]!.text()).toContain('Step 2 of 3')
        expect(w.text()).toContain('3 of 12 packs')
        expect(w.find('[role="progressbar"]').attributes('aria-valuenow')).toBe('25')
    })
})
