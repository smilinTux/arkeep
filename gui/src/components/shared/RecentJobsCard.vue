<script setup lang="ts">
/**
 * RecentJobsCard is the Activity tab of a detail page: the latest jobs of a
 * destination, policy or agent (backups, retention sweeps, checks, repairs),
 * each a link to the job, and a link to all of them on the Jobs page.
 */
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, CalendarClock, RefreshCw } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import SectionCard from '@/components/shared/SectionCard.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { EMPTY_VALUE, formatElapsed } from '@/lib/format'
import type { Job } from '@/types'

withDefaults(defineProps<{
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
const router = useRouter()
</script>

<template>
    <SectionCard :title="t('jobsCard.title')" body-class="px-0 sm:px-0 pb-0 pt-3 gap-0">
        <template #actions>
            <Button variant="ghost" size="icon" class="size-8" :disabled="loading"
                :aria-label="t('common.refresh')" @click="emit('refresh')">
                <RefreshCw class="w-4 h-4" :class="{ 'motion-safe:animate-spin': loading }" />
            </Button>
        </template>
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead v-if="showType" class="pl-5">{{ t('jobsCard.colType') }}</TableHead>
                    <TableHead :class="{ 'pl-5': !showType }">{{ t('jobsCard.colStatus') }}</TableHead>
                    <TableHead v-if="showFor" class="hidden md:table-cell">{{ t('jobsCard.colFor') }}</TableHead>
                    <TableHead>{{ t('jobsCard.colStarted') }}</TableHead>
                    <TableHead class="hidden sm:table-cell pr-5 text-right">{{ t('jobsCard.colDuration') }}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                <template v-if="loading">
                    <TableRow v-for="n in 3" :key="n">
                        <TableCell v-if="showType" class="pl-5"><Skeleton class="h-4 w-16" /></TableCell>
                        <TableCell :class="{ 'pl-5': !showType }"><Skeleton class="h-5 w-20" /></TableCell>
                        <TableCell v-if="showFor" class="hidden md:table-cell"><Skeleton class="h-4 w-24" /></TableCell>
                        <TableCell><Skeleton class="h-4 w-16" /></TableCell>
                        <TableCell class="hidden sm:table-cell pr-5"><Skeleton class="ml-auto h-4 w-12" /></TableCell>
                    </TableRow>
                </template>
                <TableRow v-else-if="jobs.length === 0">
                    <TableCell :colspan="5">
                        <div class="flex flex-col items-center gap-3 py-12 text-center">
                            <div class="rounded-full bg-muted p-3"><CalendarClock class="w-6 h-6 text-muted-foreground" aria-hidden="true" /></div>
                            <div>
                                <p class="text-sm font-medium">{{ t('jobsCard.empty') }}</p>
                                <p class="mt-1 text-xs text-muted-foreground">{{ emptyDetail ?? t('jobsCard.emptyDetail') }}</p>
                            </div>
                        </div>
                    </TableCell>
                </TableRow>
                <template v-else>
                    <TableRow v-for="job in jobs" :key="job.id" class="cursor-pointer" data-testid="activity-row"
                        @click="router.push(`/jobs/${job.id}`)">
                        <TableCell v-if="showType" class="pl-5 text-sm font-medium">
                            <RouterLink :to="{ name: 'job-detail', params: { id: job.id } }" class="hover:underline underline-offset-4" @click.stop>
                                {{ jobTypeLabel(job.type) }}
                            </RouterLink>
                        </TableCell>
                        <TableCell :class="{ 'pl-5': !showType }"><StatusBadge v-bind="jobBadge(job.status)" /></TableCell>
                        <TableCell v-if="showFor" class="hidden md:table-cell max-w-56 truncate text-sm text-muted-foreground">
                            {{ job.policy_name || job.agent_name || EMPTY_VALUE }}
                        </TableCell>
                        <TableCell class="text-sm text-muted-foreground"><TimeAgo :value="job.started_at || job.created_at" /></TableCell>
                        <TableCell class="hidden sm:table-cell pr-5 text-right text-sm tabular-nums text-muted-foreground">
                            {{ job.started_at ? formatElapsed(job.started_at, job.ended_at) : EMPTY_VALUE }}
                        </TableCell>
                    </TableRow>
                </template>
            </TableBody>
        </Table>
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
