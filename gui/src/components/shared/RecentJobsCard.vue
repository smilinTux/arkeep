<script setup lang="ts">
/**
 * RecentJobsCard is the Activity tab of a detail page: the latest jobs of a
 * destination, policy or agent (backups, retention sweeps, checks, repairs),
 * each a link to the job, and a link to all of them on the Jobs page. It is
 * a ResponsiveList, so on a phone every job is a card.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowRight, CalendarClock, RefreshCw } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import SectionCard from '@/components/shared/SectionCard.vue'
import JobRunStatus from '@/components/jobs/JobRunStatus.vue'
import { useNow } from '@/composables/useNow'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import { jobTypeLabel } from '@/lib/jobUtils'
import { EMPTY_VALUE, formatElapsed } from '@/lib/format'
import type { Job } from '@/types'

const props = withDefaults(defineProps<{
    jobs: Job[]
    loading: boolean
    /** Query of the Jobs page that lists all of them ({ destination_id }). */
    allQuery: Record<string, string>
    /** The column that tells the jobs apart; off when they all share it. */
    showFor?: boolean
    showType?: boolean
    /** Says what would run here, under "No jobs yet". */
    emptyDetail?: string
}>(), { showFor: true, showType: true, emptyDetail: undefined })
const emit = defineEmits<{ refresh: [] }>()

const { t } = useI18n()
// Ticks the duration of running jobs.
const now = useNow()

// On a phone: the job type leads, the status sits in the corner, then when
// it started and how long it took.
const columns = computed<ListColumn[]>(() => [
    ...(props.showType ? [{ key: 'type', label: t('jobsCard.colType'), mobile: 'title', class: 'text-sm font-medium' } satisfies ListColumn] : []),
    { key: 'status', label: t('jobsCard.colStatus'), mobile: props.showType ? 'status' : 'title' },
    ...(props.showFor ? [{ key: 'for', label: t('jobsCard.colFor'), from: 'lg', class: 'max-w-56 truncate text-sm text-muted-foreground' } satisfies ListColumn] : []),
    { key: 'started', label: t('jobsCard.colStarted'), class: 'text-sm text-muted-foreground' },
    { key: 'duration', label: t('jobsCard.colDuration'), mobileLabel: true, class: 'text-sm tabular-nums text-muted-foreground @lg:text-right', headClass: 'text-right' },
])

function jobName(job: Job): string {
    return jobTypeLabel(job.type)
}
</script>

<template>
    <SectionCard :title="t('jobsCard.title')" body-class="px-0 sm:px-0 pb-0 pt-3 gap-0">
        <template #actions>
            <Button variant="ghost" size="icon" class="size-8" :disabled="loading"
                :aria-label="t('common.refresh')" @click="emit('refresh')">
                <RefreshCw class="w-4 h-4" :class="{ 'motion-safe:animate-spin': loading }" />
            </Button>
        </template>
        <!-- The table lines up with the card title; the cards keep their own padding. -->
        <div class="[&_td:first-child]:pl-5 [&_th:first-child]:pl-5 [&_td:last-child]:pr-5 [&_th:last-child]:pr-5"
            data-testid="activity-list">
            <ResponsiveList :items="jobs" :columns="columns" :loading="loading" :skeleton-rows="3" flush
                :label="t('jobsCard.title')" :to="(job) => ({ name: 'job-detail', params: { id: job.id } })"
                :row-label="(job) => jobName(job)">
                <template #type="{ item: job }">{{ jobName(job) }}</template>
                <template #status="{ item: job }"><JobRunStatus :job="job" /></template>
                <template #for="{ item: job }">{{ job.policy_name || job.agent_name || EMPTY_VALUE }}</template>
                <template #started="{ item: job }"><TimeAgo :value="job.started_at || job.created_at" /></template>
                <template #duration="{ item: job }">
                    {{ job.started_at ? formatElapsed(job.started_at, job.ended_at, now) : EMPTY_VALUE }}
                </template>
                <template #empty>
                    <EmptyState :icon="CalendarClock" :title="t('jobsCard.empty')"
                        :description="emptyDetail ?? t('jobsCard.emptyDetail')" compact />
                </template>
            </ResponsiveList>
        </div>
        <div class="flex justify-end border-t px-5 py-2.5">
            <Button variant="ghost" size="sm" as-child class="-mr-2">
                <RouterLink :to="{ name: 'jobs', query: allQuery }">
                    {{ t('jobsCard.allJobs') }}
                    <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                </RouterLink>
            </Button>
        </div>
    </SectionCard>
</template>
