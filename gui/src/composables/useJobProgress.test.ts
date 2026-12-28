import { describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'

const { handlers, unsubscribe } = vi.hoisted(() => ({
    handlers: new Map<string, (msg: unknown) => void>(),
    unsubscribe: vi.fn(),
}))
vi.mock('@/services/websocket', () => ({
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    wsClient: {
        subscribe: (topic: string, handler: (msg: unknown) => void) => {
            handlers.set(topic, handler)
            return unsubscribe
        },
    },
}))

import { useJobProgress } from './useJobProgress'
import type { Job } from '@/types'

const job = (status: Job['status'], progress?: Job['progress']) =>
    ({ id: 'job-1', status, progress }) as Pick<Job, 'id' | 'status' | 'progress'>

const progress = (percent: number, at: string) => ({
    percent_done: percent, bytes_done: 0, total_bytes: 0, files_done: 0, total_files: 0, seconds_elapsed: 0, updated_at: at,
})

describe('useJobProgress', () => {
    it('keeps the latest job.progress of each job and prefers the newer source', () => {
        const scope = effectScope()
        const { progressOf } = scope.run(() => useJobProgress())!
        const send = handlers.get('changes')!

        expect(progressOf(job('running'))).toBeUndefined()
        // Progress the API returned with the job.
        const fromApi = progress(0.2, '2026-12-03T02:53:00Z')
        expect(progressOf(job('running', fromApi))?.percent_done).toBe(0.2)

        send({ type: 'job.progress', payload: { job_id: 'job-1', ...progress(0.4, '2026-12-03T02:53:05Z') } })
        expect(progressOf(job('running', fromApi))?.percent_done).toBe(0.4)
        // A refetched job newer than the last message wins.
        expect(progressOf(job('running', progress(0.5, '2026-12-03T02:53:06Z')))?.percent_done).toBe(0.5)

        // Other messages on the topic are ignored.
        send({ type: 'change', payload: { type: 'jobs', id: 'job-1' } })
        expect(progressOf(job('running'))?.percent_done).toBe(0.4)

        // The progress of a server self-backup job comes on the admin topic.
        handlers.get('changes:admin')!({ type: 'job.progress', payload: { job_id: 'job-2', ...progress(0.7, '2026-12-03T02:53:07Z') } })
        expect(progressOf({ id: 'job-2', status: 'running' })?.percent_done).toBe(0.7)

        // A job that is no longer running has no progress.
        expect(progressOf(job('succeeded', fromApi))).toBeUndefined()

        scope.stop()
        expect(unsubscribe).toHaveBeenCalledTimes(2)
    })
})
