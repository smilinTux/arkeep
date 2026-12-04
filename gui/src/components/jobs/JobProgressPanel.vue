<script setup lang="ts">
/**
 * JobProgressPanel is the live progress of a job on its page. A backup lists
 * its destinations in the order they are written: the finished ones with
 * their result, the one being written with its bar, rate, size and file
 * counts, time left and the files restic is reading, and the ones still to
 * come. Once restic has read everything it still uploads and saves the
 * snapshot without reporting progress: the row then says so, with a bar that
 * shows no share, instead of claiming 100%. With an upload limit the agent
 * estimates the upload, and the row shows that estimate, labelled as one. An integrity check shows its phases as steps. Other jobs (retention,
 * repair, restore) report no progress, and say so.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleCheck, Circle, FileText, LoaderCircle, TerminalSquare, TriangleAlert } from '@lucide/vue'
import { Progress } from '@/components/ui/progress'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import StatusDot from '@/components/shared/StatusDot.vue'
import { checkPercent, checkPhaseLabel, jobBadge, statusIcon } from '@/lib/jobUtils'
import { jobStatus, type Status } from '@/lib/status'
import { averageRate, backupStage, CHECK_PHASES, currentDestinationId, finishingUpload, readingSecondsLeft, readingUpload, runningPercent, secondsLeft, splitPath, wholePercent } from '@/lib/jobProgress'
import { formatBytes, formatCount, formatDuration, formatElapsed, formatRate } from '@/lib/format'
import type { Job, JobDestination, JobProgress } from '@/types'

const props = withDefaults(defineProps<{
    job: Job
    /** The last progress of the job; null before the first one. */
    progress: JobProgress | null
    /** The files restic is reading now (backups). */
    currentFiles?: string[]
    /** Files restic could not read so far (backups). */
    errorCount?: number
    /** Items done and in all in the current check phase, when restic counts them. */
    checkCounts?: { done: number; total: number; unit: string } | null
    /** Current transfer rate in bytes per second, when measured; the average rate otherwise. */
    rate?: number | null
}>(), {
    currentFiles: () => [],
    errorCount: 0,
    checkCounts: null,
    rate: null,
})

const { t } = useI18n()

// Literal class names so Tailwind generates them.
const STATUS_TEXT: Record<Status, string> = {
    healthy: 'text-status-healthy',
    warning: 'text-status-warning',
    failing: 'text-status-failing',
    stale: 'text-status-stale',
    running: 'text-status-running',
    idle: 'text-status-idle',
}

const started = computed(() => props.job.status === 'running')
const isCheck = computed(() => props.job.type === 'check' || !!props.progress?.phase)
const destinations = computed<JobDestination[]>(() => props.job.destinations ?? [])
const currentId = computed(() => (started.value ? currentDestinationId(props.job, props.progress) : null))
const finished = (d: JobDestination) => d.status !== 'pending' && d.status !== 'running'
const doneCount = computed(() => destinations.value.filter(finished).length)

type RowState = 'done' | 'current' | 'next'
function rowState(d: JobDestination): RowState {
    if (finished(d)) return 'done'
    return d.destination_id === currentId.value ? 'current' : 'next'
}

// The progress shown on the current row: only once it is about that
// destination (an agent that names none is taken at its word).
const rowProgress = computed(() => {
    const p = props.progress
    if (!p || p.phase) return null
    if (p.destination_id && p.destination_id !== currentId.value) return null
    return p
})
// restic counts the files before it knows the total (the share done means
// little until then), reads them, then uploads and saves the snapshot
// without reporting progress (see backupStage).
const stage = computed(() => (rowProgress.value ? backupStage(rowProgress.value) : null))
const counting = computed(() => stage.value === 'counting')
const finishing = computed(() => stage.value === 'finishing')
// null while finishing: the bar then shows no share.
const percent = computed(() => (rowProgress.value ? runningPercent(rowProgress.value) : 0))
const rounded = computed(() => wholePercent(percent.value ?? 0))
// The rate restic measures is the read rate, which says nothing once
// everything is read.
const rate = computed(() => finishing.value ? null : props.rate ?? (rowProgress.value ? averageRate(rowProgress.value) : null))
// The agent's estimate of a throttled upload: while restic reads (the time
// left then adds the backlog still to upload) and once everything is read.
const reading = computed(() => (rowProgress.value ? readingUpload(rowProgress.value) : null))
const upload = computed(() => (rowProgress.value ? finishingUpload(rowProgress.value) : null))
const left = computed(() => {
    if (!rowProgress.value) return null
    return reading.value ? readingSecondsLeft(rowProgress.value, rate.value) : secondsLeft(rowProgress.value, rate.value)
})
const files = computed(() => props.currentFiles.slice(0, 2).map(splitPath))

// Integrity check phases. restic reads pack data only when asked to, so the
// data step appears once it starts.
const phaseIndex = computed(() => CHECK_PHASES.indexOf((props.progress?.phase ?? 'index') as (typeof CHECK_PHASES)[number]))
const phases = computed(() => CHECK_PHASES.slice(0, props.progress?.phase === 'data' ? 4 : 3))
const checkDone = computed(() => (props.checkCounts ? checkPercent(props.checkCounts.done, props.checkCounts.total) : 0))
</script>

<template>
    <section aria-labelledby="job-progress-title" class="overflow-hidden rounded-xl border bg-card"
        data-testid="job-progress">
        <header class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b px-4 py-3 sm:px-5">
            <h2 id="job-progress-title" class="text-base font-semibold">{{ t('jobProgress.title') }}</h2>
            <div class="flex items-center gap-3 text-xs text-muted-foreground tabular-nums">
                <span v-if="!isCheck && destinations.length > 1">
                    {{ t('jobProgress.destinationsDone', destinations.length, { named: { done: doneCount, total: destinations.length } }) }}
                </span>
                <span class="inline-flex items-center gap-1.5">
                    <StatusDot status="running" decorative />
                    {{ t('jobProgress.live') }}
                </span>
            </div>
        </header>

        <!-- Integrity check: its phases as steps -->
        <div v-if="isCheck" class="flex flex-col gap-4 p-4 sm:p-5">
            <p v-if="destinations[0]" class="text-sm font-medium">{{ destinations[0].destination_name }}</p>
            <ol class="grid gap-2" :class="phases.length === 4 ? 'grid-cols-2 sm:grid-cols-4' : 'grid-cols-1 sm:grid-cols-3'">
                <li v-for="(phase, i) in phases" :key="phase"
                    class="flex items-center gap-2 rounded-lg border px-3 py-2 text-xs"
                    :class="started && progress && i === phaseIndex
                        ? 'border-status-running-solid/50 bg-status-running-soft text-status-running'
                        : started && progress && i < phaseIndex ? 'text-foreground' : 'text-muted-foreground'"
                    :aria-current="started && progress && i === phaseIndex ? 'step' : undefined">
                    <CircleCheck v-if="started && progress && i < phaseIndex" class="size-4 shrink-0 text-status-healthy" aria-hidden="true" />
                    <LoaderCircle v-else-if="started && progress && i === phaseIndex" class="size-4 shrink-0 motion-safe:animate-spin" aria-hidden="true" />
                    <Circle v-else class="size-4 shrink-0" aria-hidden="true" />
                    <span class="sr-only">{{ t('jobProgress.checkStep', { n: i + 1, total: phases.length }) }}</span>
                    <span class="min-w-0">{{ checkPhaseLabel(phase) }}</span>
                </li>
            </ol>
            <template v-if="started && progress?.phase">
                <div class="flex items-baseline justify-between gap-3 text-sm">
                    <span class="font-medium">{{ checkPhaseLabel(progress.phase) }}</span>
                    <span v-if="checkCounts && checkCounts.total > 0" class="text-xs text-muted-foreground tabular-nums">
                        {{ t('jobProgress.checkCount', { done: formatCount(checkCounts.done), total: formatCount(checkCounts.total), unit: checkCounts.unit }) }}
                    </span>
                </div>
                <Progress v-if="checkCounts && checkCounts.total > 0" :model-value="checkDone" class="h-2"
                    indicator-class="bg-status-running-solid"
                    :aria-label="t('jobProgress.ariaDone', { n: wholePercent(checkDone) })" />
            </template>
            <p v-else class="text-sm text-muted-foreground">
                {{ started ? t('jobProgress.preparing') : t('jobProgress.waitingToStart') }}
            </p>
        </div>

        <!-- Backup (and any job with destinations): one row per destination -->
        <ol v-else-if="destinations.length" class="divide-y">
            <li v-for="(d, i) in destinations" :key="d.id"
                class="px-4 py-4 sm:px-5 motion-safe:transition-colors"
                :class="rowState(d) === 'current' ? 'bg-status-running-soft/40' : ''"
                :aria-current="rowState(d) === 'current' ? 'step' : undefined"
                :data-state="rowState(d)">
                <div class="flex items-start gap-3">
                    <!-- Step marker: the result once done, the position otherwise -->
                    <span class="mt-px flex size-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium tabular-nums"
                        :class="{
                            'border-status-running-solid/60 bg-status-running-soft text-status-running': rowState(d) === 'current',
                            'border-transparent': rowState(d) === 'done',
                            'text-muted-foreground': rowState(d) === 'next',
                        }" aria-hidden="true">
                        <component :is="statusIcon(d.status)" v-if="rowState(d) === 'done'" class="size-5"
                            :class="STATUS_TEXT[jobStatus(d.status)]" />
                        <template v-else>{{ i + 1 }}</template>
                    </span>

                    <div class="flex min-w-0 flex-1 flex-col gap-2">
                        <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                            <p class="min-w-0 truncate font-medium">{{ d.destination_name }}</p>

                            <!-- Being written: share done and rate -->
                            <div v-if="rowState(d) === 'current' && rowProgress"
                                class="flex items-baseline gap-3 tabular-nums">
                                <span v-if="rate" class="text-xs text-muted-foreground">{{ formatRate(rate) }}</span>
                                <span v-else-if="upload" class="text-xs text-muted-foreground" data-testid="job-progress-upload-rate">
                                    {{ t('jobProgress.uploadRate', { rate: formatRate(upload.rate) }) }}
                                </span>
                                <span v-if="finishing" class="text-sm font-medium" data-testid="job-progress-stage">{{ t('jobProgress.finishing') }}</span>
                                <span v-else class="text-lg font-semibold leading-none">{{ t('jobProgress.percent', { n: rounded }) }}</span>
                            </div>
                            <!-- Finished: result, size added, time taken -->
                            <div v-else-if="rowState(d) === 'done'"
                                class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground tabular-nums">
                                <span v-if="d.status === 'succeeded'">{{ t('jobProgress.added', { size: formatBytes(d.size_bytes) }) }}</span>
                                <span v-if="d.started_at">{{ formatElapsed(d.started_at, d.ended_at) }}</span>
                                <StatusBadge v-bind="jobBadge(d.status)" />
                            </div>
                            <!-- Still to come -->
                            <span v-else-if="rowState(d) === 'next'"
                                class="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                                <StatusDot status="idle" decorative />
                                {{ started ? t('jobProgress.upNext') : t('jobProgress.waitingToStart') }}
                            </span>
                        </div>

                        <p v-if="rowState(d) === 'done' && d.error" class="text-xs text-muted-foreground">{{ d.error }}</p>

                        <template v-if="rowState(d) === 'current'">
                            <template v-if="rowProgress">
                                <Progress :model-value="percent" class="h-2" indicator-class="bg-status-running-solid"
                                    :aria-label="finishing
                                        ? t('jobProgress.ariaFinishing', { name: d.destination_name })
                                        : t('jobProgress.ariaDestination', { name: d.destination_name, n: rounded })" />
                                <p class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground tabular-nums">
                                    <span v-if="counting">{{ t('jobProgress.counting') }}</span>
                                    <template v-else-if="finishing && upload">
                                        <span data-testid="job-progress-upload">
                                            {{ t('jobProgress.uploadEstimate', { done: formatBytes(upload.done), total: formatBytes(upload.total) }) }}
                                        </span>
                                        <span class="text-foreground">{{ t('jobProgress.timeLeftEstimate', { time: formatDuration(upload.secondsLeft) }) }}</span>
                                    </template>
                                    <span v-else-if="finishing" data-testid="job-progress-finishing">
                                        {{ t('jobProgress.finishingDetail', { size: formatBytes(rowProgress.total_bytes) }) }}
                                    </span>
                                    <template v-else>
                                        <span>{{ t('jobProgress.reading') }}</span>
                                        <span>{{ t('jobProgress.bytesOf', { done: formatBytes(rowProgress.bytes_done), total: formatBytes(rowProgress.total_bytes) }) }}</span>
                                        <span>{{ t('jobProgress.filesOf', rowProgress.total_files, { named: { done: formatCount(rowProgress.files_done), total: formatCount(rowProgress.total_files) } }) }}</span>
                                        <span v-if="reading" data-testid="job-progress-upload-sent">
                                            {{ t('jobProgress.uploadSoFar', { done: formatBytes(reading.done), total: formatBytes(reading.total) }) }}
                                        </span>
                                    </template>
                                    <span v-if="left !== null && reading" class="text-foreground" data-testid="job-progress-left-estimate">{{ t('jobProgress.timeLeftEstimate', { time: formatDuration(left) }) }}</span>
                                    <span v-else-if="left !== null" class="text-foreground">{{ t('jobProgress.timeLeft', { time: formatDuration(left) }) }}</span>
                                </p>
                                <p v-if="rowProgress.source" class="flex items-center gap-1.5 text-xs text-muted-foreground">
                                    <TerminalSquare class="size-3.5 shrink-0" aria-hidden="true" />
                                    {{ t('jobProgress.commandSource', { name: rowProgress.source }) }}
                                </p>
                                <div v-if="files.length && !finishing" class="flex flex-col gap-1">
                                    <span class="sr-only">{{ t('jobProgress.nowReading') }}</span>
                                    <p v-for="(f, n) in files" :key="n" :title="f.dir + f.name"
                                        class="flex min-w-0 items-center gap-1.5 font-mono text-xs">
                                        <FileText class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                                        <span class="min-w-0 truncate text-muted-foreground">{{ f.dir }}</span>
                                        <span class="max-w-[70%] shrink-0 truncate">{{ f.name }}</span>
                                    </p>
                                </div>
                                <p v-if="errorCount > 0" class="flex items-center gap-1.5 text-xs text-status-warning">
                                    <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
                                    {{ t('jobProgress.readErrors', errorCount, { named: { n: errorCount } }) }}
                                </p>
                            </template>
                            <p v-else class="flex items-center gap-2 text-sm text-muted-foreground">
                                <LoaderCircle class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                                {{ job.type === 'backup' ? t('jobProgress.preparing') : t('jobProgress.noProgress') }}
                            </p>
                        </template>
                    </div>
                </div>
            </li>
        </ol>

        <!-- No destinations (a restore): restic reports no progress for it -->
        <p v-else class="flex items-center gap-2 p-4 text-sm text-muted-foreground sm:p-5">
            <LoaderCircle v-if="started" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
            {{ started ? t('jobProgress.noProgress') : t('jobProgress.waitingToStart') }}
        </p>
    </section>
</template>
