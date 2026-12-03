import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import JobDetailPage from './JobDetailPage.vue'
import { wsClient } from '@/services/websocket'

const { api, ws } = vi.hoisted(() => ({
    api: vi.fn(),
    ws: { handler: null as null | ((msg: unknown) => void) },
}))
vi.mock('@/services/api', () => ({
    api,
    apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))
vi.mock('@/services/websocket', async (importOriginal) => ({
    ...(await importOriginal<typeof import('@/services/websocket')>()),
    useWebSocket: (_topic: string, handler: (msg: unknown) => void) => {
        ws.handler = handler
    },
}))
vi.mock('@/composables/useLiveRefresh', () => ({ useLiveRefresh: () => {} }))

const dest = (id: string, name: string, status = 'pending') => ({
    id: `jd-${id}`, destination_id: id, destination_name: name, status, snapshot_id: '', size_bytes: 0,
    started_at: null, ended_at: null, error: '',
})

function runningJob(progress?: unknown) {
    return {
        data: {
            id: 'job-1', policy_id: 'p', policy_name: 'Photo library', agent_id: 'a', agent_name: 'nas-01',
            type: 'backup', status: 'running', error: '', started_at: '2026-12-03T02:52:00Z', ended_at: null,
            created_at: '2026-12-03T02:52:00Z', destinations: [dest('usb', 'USB rotation disk'), dest('nas', 'Primary NAS')],
            progress,
        },
    }
}

function log(message: string, timestamp = '2026-12-03T02:53:04Z') {
    ws.handler!({ type: 'job.log', topic: 'job:job-1', payload: { job_id: 'job-1', level: 'info', message, timestamp } })
}

const stored = (id: string, message: string, timestamp: string) => ({ id, level: 'info', message, timestamp })

describe('JobDetailPage', () => {
    beforeEach(() => {
        api.mockReset()
        ws.handler = null
    })

    async function mount(progress?: unknown) {
        api.mockImplementation((url: string) =>
            Promise.resolve(url.endsWith('/logs') ? { data: [{ id: 'l1', level: 'info', message: 'backup started', timestamp: '2026-12-03T02:52:00Z' }] } : runningJob(progress)))
        const { wrapper } = await mountPage(JobDetailPage, { path: '/jobs/job-1' })
        return wrapper
    }

    const states = (w: Awaited<ReturnType<typeof mount>>) => w.findAll('li[data-state]').map((r) => r.attributes('data-state'))

    it('starts from the progress the server kept, then follows each destination live', async () => {
        const w = await mount({ destination_id: 'usb', percent_done: 0.3, bytes_done: 300, total_bytes: 1000, files_done: 3, total_files: 10, seconds_elapsed: 5, updated_at: '2026-12-03T02:53:00Z' })
        expect(w.get('[data-testid="job-progress"]').text()).toContain('30%')
        expect(states(w)).toEqual(['current', 'next'])

        log(JSON.stringify({ message_type: 'status', destination_id: 'usb', percent_done: 0.58, bytes_done: 580, total_bytes: 1000, files_done: 6, total_files: 10, seconds_remaining: 45, current_files: ['/srv/photos/clip-4.mov'] }))
        await flushPromises()
        const panel = w.get('[data-testid="job-progress"]').text()
        expect(panel).toContain('58%')
        expect(panel).toContain('about 45s left')
        expect(panel).toContain('clip-4.mov')

        // The second destination starts again from zero: its first event is
        // shown, not dropped for being lower than the first one's.
        log(JSON.stringify({ message_type: 'status', destination_id: 'nas', percent_done: 0.05, bytes_done: 50, total_bytes: 1000, files_done: 0, total_files: 10 }))
        await flushPromises()
        // (The first one shows its result once the job is refreshed.)
        expect(states(w)).toEqual(['next', 'current'])
        expect(w.findAll('li[data-state]')[1]!.text()).toContain('5%')
    })

    it('ignores a late event of a destination below the progress shown', async () => {
        const w = await mount()
        log(JSON.stringify({ message_type: 'status', destination_id: 'usb', percent_done: 0.6, bytes_done: 600, total_bytes: 1000, files_done: 6, total_files: 10 }))
        log(JSON.stringify({ message_type: 'status', destination_id: 'usb', percent_done: 0.4, bytes_done: 400, total_bytes: 1000, files_done: 4, total_files: 10 }))
        await flushPromises()
        expect(w.get('[data-testid="job-progress"]').text()).toContain('60%')
    })

    it('shows the log live, without the restic events, naming destinations', async () => {
        const w = await mount()
        expect(w.text()).toContain('Live log')
        log('backing up to destination usb')
        log(JSON.stringify({ message_type: 'status', percent_done: 0.1 }))
        await flushPromises()
        const lines = w.get('[data-testid="job-log"]').findAll('li').map((l) => l.text())
        expect(lines).toHaveLength(2)
        expect(lines[1]).toContain('backing up to destination USB rotation disk')
    })

    describe('log of a page opened while the job runs', () => {
        let storedLogs: ReturnType<typeof stored>[] = []

        async function mountWithLogs() {
            api.mockImplementation((url: string) =>
                Promise.resolve(url.endsWith('/logs') ? { data: [...storedLogs] } : runningJob()))
            const { wrapper } = await mountPage(JobDetailPage, { path: '/jobs/job-1' })
            return wrapper
        }
        const lines = (w: Awaited<ReturnType<typeof mountWithLogs>>) =>
            w.get('[data-testid="job-log"]').findAll('li').map((l) => l.text())

        beforeEach(() => {
            // Opened from the Run Now toast: nothing is stored yet, and the
            // first lines went out live before the page subscribed.
            storedLogs = []
        })
        afterEach(() => {
            vi.useRealTimers()
            vi.restoreAllMocks()
        })

        it('fetches the stored log again while the job runs and fills in the lines it missed', async () => {
            vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
            const w = await mountWithLogs()
            expect(w.text()).toContain('Waiting for the first log line.')

            log('backing up to destination usb', '2026-12-03T02:52:05Z')
            storedLogs = [
                stored('l1', 'backup started', '2026-12-03T02:52:00Z'),
                stored('l2', 'backing up to destination usb', '2026-12-03T02:52:05Z'),
            ]
            vi.advanceTimersByTime(5_000)
            await flushPromises()
            const shown = lines(w)
            expect(shown).toHaveLength(2)
            expect(shown[0]).toContain('backup started')
            expect(shown[1]).toContain('backing up to destination USB rotation disk')
        })

        it('fetches the log when the socket comes back', async () => {
            let reconnect: (() => void) | null = null
            vi.spyOn(wsClient, 'onReconnect').mockImplementation((listener) => {
                reconnect = listener
                return () => {}
            })
            const w = await mountWithLogs()
            storedLogs = [stored('l1', 'backup started', '2026-12-03T02:52:00Z')]
            reconnect!()
            await flushPromises()
            expect(lines(w)[0]).toContain('backup started')
        })

        it('fetches the log when the job ends, keeping the live lines not stored yet', async () => {
            const w = await mountWithLogs()
            log('destination usb done', '2026-12-03T02:53:10Z')
            storedLogs = [stored('l1', 'backup started', '2026-12-03T02:52:00Z')]
            ws.handler!({ type: 'job.status', topic: 'job:job-1', payload: { job_id: 'job-1', status: 'succeeded', finished_at: '2026-12-03T02:53:11Z' } })
            await flushPromises()
            const shown = lines(w)
            expect(shown).toHaveLength(2)
            expect(shown[0]).toContain('backup started')
            expect(shown[1]).toContain('destination USB rotation disk done')
        })
    })
})
