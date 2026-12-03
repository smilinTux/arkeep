<script setup lang="ts">
/**
 * RunningJobsIndicator sits in the top bar while jobs run: "2 running", with
 * a popover listing them with their live progress. It is hidden when nothing
 * runs, and kept current by the jobs change events and job.progress.
 */
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import StatusDot from '@/components/shared/StatusDot.vue'
import JobProgressBar from '@/components/jobs/JobProgressBar.vue'
import { useJobProgress } from '@/composables/useJobProgress'
import { useLiveRefresh } from '@/composables/useLiveRefresh'
import { useNow } from '@/composables/useNow'
import { requestOrder } from '@/lib/requestOrder'
import { jobTypeLabel } from '@/lib/jobUtils'
import { formatElapsed } from '@/lib/format'
import { api } from '@/services/api'
import type { ApiResponse, Job } from '@/types'

// How many running jobs the popover lists; the rest are a link away.
const SHOWN = 5

const { t } = useI18n()
const { progressOf } = useJobProgress()
const now = useNow()

const jobs = ref<Job[]>([])
const total = ref(0)
const open = ref(false)

const beginRequest = requestOrder()

async function fetchRunning() {
    const request = beginRequest()
    try {
        const res = await api<ApiResponse<{ items: Job[]; total: number }>>(`/api/v1/jobs?status=running&limit=${SHOWN}`)
        if (!request.show()) return
        jobs.value = res.data.items
        total.value = res.data.total
        if (total.value === 0) open.value = false
    } catch {
        // Not worth an error in the top bar: the next change tries again.
    }
}

onMounted(fetchRunning)
useLiveRefresh('jobs', fetchRunning)
</script>

<template>
    <Popover v-if="total > 0" v-model:open="open">
        <PopoverTrigger as-child>
            <Button variant="ghost" size="sm" class="gap-2 rounded-full px-2.5"
                :aria-label="t('runningJobs.ariaLabel', total, { named: { n: total } })"
                data-testid="running-jobs">
                <StatusDot status="running" decorative />
                <span class="text-xs font-medium tabular-nums">{{ t('runningJobs.count', { n: total }) }}</span>
            </Button>
        </PopoverTrigger>
        <PopoverContent align="end" class="w-80 max-w-[calc(100vw-2rem)] p-0">
            <p class="border-b px-4 py-3 text-sm font-semibold">{{ t('runningJobs.title') }}</p>
            <ul class="max-h-80 divide-y overflow-y-auto">
                <li v-for="job in jobs" :key="job.id">
                    <RouterLink :to="`/jobs/${job.id}`"
                        class="flex flex-col gap-2 px-4 py-3 outline-none hover:bg-muted/50 focus-visible:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                        @click="open = false">
                        <div class="flex min-w-0 items-baseline justify-between gap-3">
                            <span class="truncate text-sm font-medium">{{ job.policy_name || jobTypeLabel(job.type) }}</span>
                            <span class="shrink-0 text-xs text-muted-foreground tabular-nums">
                                {{ formatElapsed(job.started_at, null, now) }}
                            </span>
                        </div>
                        <span class="truncate text-xs text-muted-foreground">
                            {{ jobTypeLabel(job.type) }} · {{ job.agent_name }}
                        </span>
                        <JobProgressBar v-if="progressOf(job)" :progress="progressOf(job)!" />
                    </RouterLink>
                </li>
            </ul>
            <div class="border-t p-2">
                <p v-if="total > jobs.length" class="px-2 pb-1 text-xs text-muted-foreground">
                    {{ t('runningJobs.more', { n: total - jobs.length }) }}
                </p>
                <Button variant="ghost" size="sm" class="w-full" as-child>
                    <RouterLink to="/jobs?status=running" @click="open = false">{{ t('runningJobs.viewAll') }}</RouterLink>
                </Button>
            </div>
        </PopoverContent>
    </Popover>
</template>
