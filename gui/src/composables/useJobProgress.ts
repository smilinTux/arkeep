// useJobProgress: the live progress of running jobs, for the pages that list
// them (job list, dashboard, policy and agent pages, the running jobs
// indicator).
//
// The server publishes a job.progress message on the changes topic, which
// every connection receives, at most once a second per running job, and on
// the admin changes topic for a server self-backup job. One shared
// subscription to both keeps the latest per job while any page uses it. A
// job loaded from the API may carry newer progress than the last message
// (or the only one, before the next message): progressOf takes the newer.
import { shallowReactive } from 'vue'
import { createSharedComposable, tryOnScopeDispose } from '@vueuse/core'
import { ADMIN_CHANGES_TOPIC, CHANGES_TOPIC, wsClient } from '@/services/websocket'
import type { Job, JobProgress, JobProgressPayload } from '@/types'

function newer(a: JobProgress | undefined, b: JobProgress | undefined): JobProgress | undefined {
    if (!a) return b
    if (!b) return a
    return Date.parse(a.updated_at) >= Date.parse(b.updated_at) ? a : b
}

export const useJobProgress = createSharedComposable(() => {
    const live = shallowReactive(new Map<string, JobProgress>())

    const unsubscribes = [CHANGES_TOPIC, ADMIN_CHANGES_TOPIC].map((topic) =>
        wsClient.subscribe<JobProgressPayload>(topic, (msg) => {
            if (msg.type !== 'job.progress' || !msg.payload?.job_id) return
            const { job_id, ...progress } = msg.payload
            live.set(job_id, progress)
        }),
    )
    tryOnScopeDispose(() => unsubscribes.forEach((u) => u()))

    /** The latest progress of job, if it is running and any was reported. */
    function progressOf(job: Pick<Job, 'id' | 'status' | 'progress'>): JobProgress | undefined {
        if (job.status !== 'running') return undefined
        return newer(live.get(job.id), job.progress)
    }

    return { progressOf }
})
