<script setup lang="ts">
/**
 * JobRunStatus is the status cell of a job row: the status badge and, while
 * the job runs and its agent reports progress, a compact progress bar under
 * it, kept live by useJobProgress. A failed job that still reached some of
 * its destinations shows as a partial success.
 */
import { computed } from 'vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import JobProgressBar from '@/components/jobs/JobProgressBar.vue'
import { useJobProgress } from '@/composables/useJobProgress'
import { jobBadge, type JobOutcome } from '@/lib/jobUtils'
import type { Job } from '@/types'

const props = defineProps<{
    job: Pick<Job, 'id' | 'status' | 'progress'> & JobOutcome
}>()

const { progressOf } = useJobProgress()
const progress = computed(() => progressOf(props.job))
</script>

<template>
    <div class="flex flex-col items-start gap-1.5">
        <StatusBadge v-bind="jobBadge(job)" />
        <JobProgressBar v-if="progress" :progress="progress" class="w-32 max-w-full" />
    </div>
</template>
