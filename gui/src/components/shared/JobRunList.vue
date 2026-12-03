<script setup lang="ts">
/**
 * JobRunList is a compact list of runs (a destination's last checks, a
 * policy's last backups): status, type, what it ran for, how long it took and
 * when, each row a link to the job. For a summary inside a tab; the Jobs page
 * and the Activity tabs keep the full table.
 */
import { RouterLink } from 'vue-router'
import { Skeleton } from '@/components/ui/skeleton'
import JobRunStatus from '@/components/jobs/JobRunStatus.vue'
import { useNow } from '@/composables/useNow'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { jobTypeLabel } from '@/lib/jobUtils'
import { formatDateTime, formatElapsed } from '@/lib/format'
import type { Job } from '@/types'

withDefaults(defineProps<{
    jobs: Job[]
    loading?: boolean
    /** Shown when there is no run. */
    empty: string
    /** Show the job type (off when every row has the same one). */
    showType?: boolean
    /** Show the policy, or the agent when the job has no policy. */
    showTarget?: boolean
    rows?: number
    /** A short note on a run, e.g. how much data a check read; '' for none. */
    detail?: (job: Job) => string
}>(), { loading: false, showType: true, showTarget: true, rows: 3, detail: undefined })

// Ticks the duration of running jobs.
const now = useNow()
</script>

<template>
    <div v-if="loading" class="flex flex-col gap-2">
        <Skeleton v-for="n in rows" :key="n" class="h-9 w-full" />
    </div>
    <p v-else-if="jobs.length === 0" class="py-2 text-sm text-muted-foreground">{{ empty }}</p>
    <ul v-else class="-mx-2 flex flex-col">
        <li v-for="job in jobs" :key="job.id">
            <RouterLink :to="{ name: 'job-detail', params: { id: job.id } }" data-testid="job-run"
                class="flex min-h-10 items-center gap-3 rounded-md px-2 py-1.5 transition-colors hover:bg-muted/60 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
                <!-- A fixed column, so the text of every row starts at the same place. -->
                <span class="flex min-w-26 shrink-0"><JobRunStatus :job="job" /></span>
                <span class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
                    <span v-if="showType" class="text-sm font-medium">{{ jobTypeLabel(job.type) }}</span>
                    <span v-if="showTarget && (job.policy_name || job.agent_name)"
                        class="truncate text-sm text-muted-foreground">{{ job.policy_name || job.agent_name }}</span>
                    <!-- Rows of one kind for one object: the start time is what tells them apart. -->
                    <span v-if="!showType && !showTarget" class="text-sm">
                        {{ formatDateTime(job.started_at || job.created_at) }}
                    </span>
                    <span v-if="detail && detail(job)" class="truncate text-xs text-muted-foreground">{{ detail(job) }}</span>
                </span>
                <span class="flex shrink-0 items-baseline gap-2 text-xs text-muted-foreground tabular-nums">
                    <span v-if="job.started_at" class="hidden sm:inline">
                        {{ formatElapsed(job.started_at, job.ended_at, now) }}
                    </span>
                    <TimeAgo :value="job.started_at || job.created_at" />
                </span>
            </RouterLink>
        </li>
    </ul>
</template>
