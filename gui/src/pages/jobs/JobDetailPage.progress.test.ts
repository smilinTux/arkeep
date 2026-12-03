import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import JobDetailPage from './JobDetailPage.vue'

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

function log(message: string) {
    ws.handler!({ type: 'job.log', topic: 'job:job-1', payload: { job_id: 'job-1', level: 'info', message, timestamp: '2026-12-03T02:53:04Z' } })
}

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
})
