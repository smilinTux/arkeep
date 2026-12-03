import { onMounted, ref, type Ref } from 'vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api } from '@/services/api'
import type { ApiResponse, Job, JobType } from '@/types'

/**
 * useDestinationJobs loads the latest jobs of one type on a destination (its
 * retention sweeps, its checks) for a tab's history, and keeps them current
 * as jobs change on the server.
 */
export function useDestinationJobs(destinationId: () => string, type: JobType, limit = 5): {
    jobs: Ref<Job[]>
    loading: Ref<boolean>
    refresh: (options?: FetchOptions) => Promise<void>
} {
    const jobs = ref<Job[]>([])
    const loading = ref(true)

    async function refresh({ quiet = false }: FetchOptions = {}) {
        if (!quiet) loading.value = true
        try {
            const res = await api<ApiResponse<{ items: Job[]; total: number }>>(
                `/api/v1/jobs?destination_id=${destinationId()}&type=${type}&limit=${limit}&offset=0`)
            jobs.value = res.data.items
        } catch {
            // Non-fatal: the history stays as it was.
        } finally {
            if (!quiet) loading.value = false
        }
    }

    onMounted(() => refresh())
    useLiveRefresh('jobs', refresh)
    return { jobs, loading, refresh }
}
