<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Progress } from '@/components/ui/progress'
import {
    CircleAlert,
    FileText,
    Server,
    CalendarClock,
    HardDrive,
    XCircle,
    Ban,
    Hourglass,
} from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import { useLiveRefresh } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import { useWebSocket } from '@/services/websocket'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Job, JobLog, JobStatus, JobStatusPayload, JobLogPayload, ResticProgressEvent, CheckProgressEvent, RepairParams } from '@/types'
import { destinationFailureSummary, isPartial, jobBadge, progressPercent, checkPhaseLabel, checkPercent, destinationNames, withDestinationNames } from '@/lib/jobUtils'
import { describeMessage } from '@/lib/errors'
import ErrorDetails from '@/components/shared/ErrorDetails.vue'
import { formatDateTime, formatElapsed, formatBytes, formatTime } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import StatusDot from '@/components/shared/StatusDot.vue'
import { formatParams } from '@/lib/repair'
import { checkParamsLabel } from '@/lib/check'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import type { PageAction } from '@/components/shared/pageActions'
import { toast } from '@/composables/useToast'
import { formatRestoreParams, isRestoreParams } from '@/lib/restore'

// ---------------------------------------------------------------------------
// Route
// ---------------------------------------------------------------------------

const route = useRoute()
const authStore = useAuthStore()
const { t, locale } = useI18n()

// On a phone: destination and status on top, then size and duration.
const destinationColumns = computed<ListColumn[]>(() => [
    { key: 'destination', label: t('jobDetail.colDestination'), mobile: 'title', class: 'font-medium' },
    { key: 'status', label: t('jobDetail.colStatus'), mobile: 'status' },
    { key: 'added', label: t('jobDetail.colAdded'), class: 'text-sm font-mono text-muted-foreground' },
    { key: 'duration', label: t('jobDetail.colDuration'), class: 'text-sm font-mono text-muted-foreground' },
])
const commandColumns = computed<ListColumn[]>(() => [
    { key: 'destination', label: t('jobDetail.colDestination'), mobile: 'title', class: 'font-medium' },
    { key: 'source', label: t('jobDetail.colSource'), class: 'font-mono text-sm' },
    { key: 'status', label: t('jobDetail.colStatus'), mobile: 'status' },
    { key: 'added', label: t('jobDetail.colAdded'), class: 'text-sm font-mono text-muted-foreground' },
    { key: 'duration', label: t('jobDetail.colDuration'), class: 'text-sm font-mono text-muted-foreground' },
])

// A partial success in words: "1 of 2 destinations failed: saved to Primary
// NAS, failed on Offsite S3." Without destination rows, only the count.
const partialDescription = computed(() => {
    const j = job.value
    if (!j || !isPartial(j)) return ''
    const summary = destinationFailureSummary(j)
    const dests = j.destinations ?? []
    const names = (status: string) => dests.filter((d) => d.status === status).map((d) => d.destination_name)
    const saved = names('succeeded')
    const failed = names('failed')
    if (!saved.length || !failed.length) return summary
    const list = new Intl.ListFormat(locale.value, { type: 'conjunction' })
    return t('jobDetail.partialBody', { summary, saved: list.format(saved), failed: list.format(failed) })
})
const jobId = route.params.id as string

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const job = ref<Job | null>(null)
const logs = ref<JobLog[]>([])

// The agent writes destination IDs in its log lines and errors: show names.
const names = computed(() => destinationNames(job.value))
function named(message: string): string {
    return withDestinationNames(message, names.value)
}
const jobError = computed(() => describeMessage(named(job.value?.error ?? '')))
const loading = ref(true)
const error = ref<string | null>(null)

const progressData = ref<ResticProgressEvent | CheckProgressEvent | null>(null)
const cancelling = ref(false)
const PROGRESS_KEY = `arkeep:job-progress:${jobId}`

// Terminal job states. Once the job reaches one of these, an in-flight fetch
// started while it was still running must not revert it back to a live state.
const TERMINAL: JobStatus[] = ['succeeded', 'failed', 'cancelled', 'interrupted']
const terminalSeen = ref(false)

// paramLines lists the options the job was started with: a repair's or a
// restore's. A check's are shown by checkParamsLabel instead.
const paramLines = computed(() => {
    const j = job.value
    const p = j?.params
    if (!j || !p) return []
    if (isRestoreParams(p)) return formatRestoreParams(p)
    return j.type === 'repair' ? formatParams(p as RepairParams) : []
})

// ---------------------------------------------------------------------------
// Helpers — jobBadge/formatDate/formatDuration/formatBytes imported from
//            @/lib/jobUtils
// ---------------------------------------------------------------------------

// logLevelVariant maps a log level to a Badge variant for visual distinction.
function logLevelVariant(level: string): 'secondary' | 'failing' | 'warning' {
    switch (level) {
        case 'error': return 'failing'
        case 'warn': return 'warning'
        case 'info':
        default: return 'secondary'
    }
}


// isRunning is true while the job has not yet reached a terminal state.
// Used to decide whether to subscribe to live WebSocket updates.
const isRunning = computed(() =>
    job.value?.status === 'running' || job.value?.status === 'pending' || job.value?.status === 'waiting',
)

// Cancelling is the one action of a running job: a button on wide screens,
// in the overflow menu on phones.
const headerActions = computed<PageAction[]>(() => [
    { key: 'cancel-job', label: cancelling.value ? t('jobDetail.cancelling') : t('jobDetail.cancelJob'), icon: XCircle,
        disabled: cancelling.value, hidden: loading.value || !isRunning.value || !authStore.isAdmin,
        onSelect: cancelJob },
])

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

async function fetchJob() {
    loading.value = true
    error.value = null
    progressData.value = null
    try {
        const res = await api<ApiResponse<Job>>(`/api/v1/jobs/${jobId}`)
        // Guard against a stale response: if a terminal WS status already
        // arrived, this GET may have been issued before the job finished and
        // would otherwise revert the badge to "running".
        if (terminalSeen.value && !TERMINAL.includes(res.data.status)) return
        if (TERMINAL.includes(res.data.status)) terminalSeen.value = true
        job.value = res.data

        // Restore cached progress so the bar is visible immediately on reload.
        if (isRunning.value) {
            try {
                const cached = sessionStorage.getItem(PROGRESS_KEY)
                if (cached) progressData.value = JSON.parse(cached)
            } catch { /* ignore */ }
        }

        // Fetch logs separately. For finished jobs this is the only source of
        // truth; for running jobs we load historic DB logs and then append live ones.
        await fetchLogs()
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('jobDetail.loadFailed'))
    } finally {
        loading.value = false
    }
}

// refreshJobMeta fetches only the job metadata and destinations without touching
// the logs array. Called on terminal WS status updates so that live WS log
// entries already accumulated in memory are not wiped by a potentially-stale
// DB fetch (the bulk log insert may not have completed yet at that point).
async function refreshJobMeta() {
    try {
        const res = await api<ApiResponse<Job>>(`/api/v1/jobs/${jobId}`)
        if (terminalSeen.value && !TERMINAL.includes(res.data.status)) return
        if (TERMINAL.includes(res.data.status)) terminalSeen.value = true
        job.value = res.data
    } catch {
        // Non-fatal — the current status is already updated optimistically.
    }
}

async function fetchLogs() {
    try {
        const res = await api<ApiResponse<JobLog[]>>(`/api/v1/jobs/${jobId}/logs`)
        logs.value = res.data.filter(l => !isResticJson(l.message))
    } catch {
        // Non-fatal — the job detail is still usable without logs.
    }
}

// isResticJson returns true for any restic JSON message (status/summary/error/exit_error).
// Used to filter these out of the displayed log list.
function isResticJson(msg: string): boolean {
    if (!msg || msg[0] !== '{') return false
    try { return !!JSON.parse(msg)?.message_type } catch { return false }
}

// replacesProgress reports whether progress should replace the progress shown.
// A check starts each phase from zero, so its events always do; a backup's
// percent_done only moves forward.
function replacesProgress(progress: ResticProgressEvent | CheckProgressEvent): boolean {
    const shown = progressData.value
    if (progress.message_type === 'check_status' || !shown || shown.message_type === 'check_status') return true
    return progress.percent_done >= shown.percent_done
}

// tryParseProgress returns a ResticProgressEvent only for status/summary types,
// which carry meaningful percent_done/bytes data for the progress bar, and the
// CheckProgressEvent of an integrity check.
function tryParseProgress(msg: string): ResticProgressEvent | CheckProgressEvent | null {
    try {
        const parsed = JSON.parse(msg)
        if (parsed.message_type === 'status' || parsed.message_type === 'summary') {
            return parsed as ResticProgressEvent
        }
        if (parsed.message_type === 'check_status') {
            return parsed as CheckProgressEvent
        }
    } catch {
        // not a progress event
    }
    return null
}

async function cancelJob() {
    cancelling.value = true
    try {
        await api(`/api/v1/jobs/${jobId}/cancel`, { method: 'POST' })
        toast.success(t('toast.jobCancelled'))
        // Optimistic UI: status will be updated via WebSocket event
    } catch (e: any) {
        toast.error(e, t('jobDetail.cancelFailed'))
    } finally {
        cancelling.value = false
    }
}

// ---------------------------------------------------------------------------
// Live updates via WebSocket
// ---------------------------------------------------------------------------

// useWebSocket automatically unsubscribes on component unmount.
// We subscribe unconditionally; handlers guard on the live status.

useWebSocket<JobLogPayload>(`job:${jobId}`, (msg) => {
    // Append incoming log lines (live WS stream from agent via gRPC).
    if (msg.type === 'job.log' && msg.payload) {
        const p = msg.payload
        if (isResticJson(p.message)) {
            const progress = tryParseProgress(p.message)
            if (progress && replacesProgress(progress)) {
                progressData.value = progress
                sessionStorage.setItem(PROGRESS_KEY, JSON.stringify(progress))
            }
        } else {
            logs.value.push({
                id: crypto.randomUUID(),
                level: p.level,
                message: p.message,
                timestamp: p.timestamp,
            })
        }
    }

    // Update job status when the server signals a state transition.
    // NOTE: do not guard the whole block on job.value — a fast-failing job can
    // emit its terminal status before the initial fetchJob() has resolved.
    // Dropping it there would leave the badge stuck on "running" until a manual
    // refresh. The optimistic in-memory update still requires job.value, but the
    // terminal refresh must run regardless.
    if (msg.type === 'job.status' && msg.payload) {
        const p = msg.payload as unknown as JobStatusPayload
        if (job.value) {
            job.value.status = p.status as JobStatus
            job.value.ended_at = p.finished_at ?? job.value.ended_at
        }

        // Once the job reaches a terminal state, refresh only the job metadata
        // (status, destinations, timestamps) without touching the logs array.
        // The bulk DB log insert may not have completed yet, so calling
        // fetchLogs() here would wipe live WS log entries with an empty result.
        if (TERMINAL.includes(p.status as JobStatus)) {
            terminalSeen.value = true
            sessionStorage.removeItem(PROGRESS_KEY)
            refreshJobMeta()
        }
    }
})

// ---------------------------------------------------------------------------
// Mount
// ---------------------------------------------------------------------------

onMounted(fetchJob)

// Refresh the job's metadata when it changes on the server (destinations
// finishing, a cancel, an interruption), or when the socket comes back. Only
// the metadata, like the terminal job.status handler above: the logs stay as
// they arrived live.
useLiveRefresh((c) => c.type === 'jobs' && (c.id === jobId || c.id === ''), () => refreshJobMeta())
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('jobDetail.title')" back="/jobs" :back-label="t('jobDetail.backToJobs')"
            :actions="headerActions">
            <template v-if="job" #status>
                <StatusBadge v-bind="jobBadge(job)" />
            </template>
            <template #description>
                <span class="font-mono text-xs">{{ jobId }}</span>
            </template>
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="fetchJob" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Queued behind a busy destination (issue #285) -->
        <Alert v-if="job?.status === 'waiting'">
            <Hourglass class="w-4 h-4" />
            <AlertDescription>
                {{ t('jobDetail.waitingBody') }}
            </AlertDescription>
        </Alert>

        <!-- ── Info cards ──────────────────────────────────────────────────── -->
        <div class="grid grid-cols-2 sm:grid-cols-3 gap-4">

            <!-- Policy -->
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('jobDetail.policy') }}</p>
                <Skeleton v-if="loading" class="h-5 w-3/4" />
                <div v-else class="flex items-center gap-2 text-sm font-medium">
                    <FileText class="w-4 h-4 text-muted-foreground shrink-0" />
                    <span class="truncate">{{ job?.policy_name ?? '—' }}</span>
                </div>
            </div>

            <!-- Agent -->
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('jobDetail.agent') }}</p>
                <Skeleton v-if="loading" class="h-5 w-3/4" />
                <div v-else class="flex items-center gap-2 text-sm font-medium">
                    <Server class="w-4 h-4 text-muted-foreground shrink-0" />
                    <span class="truncate">{{ job?.agent_name ?? '—' }}</span>
                </div>
            </div>

            <!-- Duration -->
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('jobDetail.duration') }}</p>
                <Skeleton v-if="loading" class="h-5 w-1/2" />
                <div v-else class="flex items-center gap-2 text-sm font-medium font-mono">
                    <CalendarClock class="w-4 h-4 text-muted-foreground shrink-0" />
                    <span>{{ formatElapsed(job?.started_at, job?.ended_at) }}</span>
                </div>
            </div>

        </div>

        <!-- Repair, check or restore parameters and requester (ADR 0026) -->
        <div v-if="!loading && job && (job.params || job.requested_by)"
            class="border rounded-md p-4 flex flex-col gap-1 text-sm" data-testid="job-params">
            <i18n-t v-if="job.requested_by" keypath="jobDetail.startedBy" tag="p" scope="global" class="text-muted-foreground">
                <template #user><span class="text-foreground">{{ job.requested_by }}</span></template>
            </i18n-t>
            <p v-if="job.type === 'check' && checkParamsLabel(job)" class="text-xs">{{ checkParamsLabel(job) }}</p>
            <p v-for="line in paramLines" :key="line" class="font-mono text-xs">
                {{ line }}
            </p>
        </div>

        <!-- Started / Finished timestamps (full width, subtle) -->
        <div v-if="!loading && job" class="flex items-center gap-6 text-sm text-muted-foreground -mt-2">
            <span>{{ t('jobDetail.started') }} <span class="text-foreground">{{ formatDateTime(job.started_at) }}</span></span>
            <span>{{ t('jobDetail.finished') }} <span class="text-foreground">{{ formatDateTime(job.ended_at) }}</span></span>
        </div>

        <!-- A partial success: name where the copy landed and where it failed -->
        <Alert v-if="!loading && job && isPartial(job)" variant="warning" data-testid="partial-alert">
            <CircleAlert class="w-4 h-4" />
            <AlertTitle>{{ t('jobDetail.partialTitle') }}</AlertTitle>
            <AlertDescription>{{ partialDescription }}</AlertDescription>
        </Alert>

        <!-- Error message (only for failed jobs) -->
        <Alert v-else-if="!loading && job?.status === 'failed' && job.error" variant="destructive">
            <XCircle class="w-4 h-4" />
            <AlertTitle v-if="jobError.kind">{{ jobError.summary }}</AlertTitle>
            <AlertDescription>
                <p>{{ jobError.kind ? jobError.hint : jobError.summary }}</p>
                <ErrorDetails v-if="jobError.details" :text="jobError.details" />
            </AlertDescription>
        </Alert>
        <Alert v-if="!loading && job?.status === 'cancelled'">
            <Ban class="w-4 h-4" />
            <AlertDescription>{{ job.error ? named(job.error) : t('jobDetail.cancelledMessage') }}</AlertDescription>
        </Alert>

        <!-- ── Destinations ────────────────────────────────────────────────── -->
        <div v-if="job?.type !== 'restore'" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.destinations') }}</p>
            <!-- Why a destination was skipped or failed (e.g. busy gate, issue #290) shows under its row -->
            <ResponsiveList :items="job?.destinations ?? []" :columns="destinationColumns" :loading="loading"
                :label="t('jobDetail.destinations')" :expanded="(dest) => !!dest.error">
                <template #destination="{ item: dest }">{{ dest.destination_name }}</template>
                <template #status="{ item: dest }">
                    <StatusBadge v-bind="jobBadge(dest.status)" />
                </template>
                <template #added="{ item: dest }">{{ formatBytes(dest.size_bytes) }}</template>
                <template #duration="{ item: dest }">{{ formatElapsed(dest.started_at, dest.ended_at) }}</template>
                <template #detail="{ item: dest }">
                    <div class="flex flex-col gap-1 px-3 py-2 text-xs">
                        <template v-if="describeMessage(dest.error).kind">
                            <p class="font-medium">{{ describeMessage(dest.error).summary }}</p>
                            <p class="text-muted-foreground">{{ describeMessage(dest.error).hint }}</p>
                            <ErrorDetails :text="named(dest.error)" />
                        </template>
                        <p v-else class="text-muted-foreground whitespace-pre-wrap break-words">{{ named(dest.error) }}</p>
                    </div>
                </template>
                <template #empty>
                    <EmptyState :icon="HardDrive" :title="t('jobDetail.noDestinationData')" :description="t('jobDetail.noDestinationDataDetail')" compact />
                </template>
            </ResponsiveList>
        </div>

        <!-- ── Command Sources ──────────────────────────────────────────────── -->
        <!-- Only shown when the policy actually has command-type sources — most
             jobs have none, so unlike Destinations there is no empty state. -->
        <div v-if="job?.command_sources?.length" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.commandSources') }}</p>
            <ResponsiveList :items="job?.command_sources ?? []" :columns="commandColumns"
                :label="t('jobDetail.commandSources')">
                <template #destination="{ item: cmd }">{{ cmd.destination_name }}</template>
                <template #source="{ item: cmd }">{{ cmd.source_name }}</template>
                <template #status="{ item: cmd }">
                    <StatusBadge v-bind="jobBadge(cmd.status)" />
                </template>
                <template #added="{ item: cmd }">{{ formatBytes(cmd.size_bytes) }}</template>
                <template #duration="{ item: cmd }">{{ formatElapsed(cmd.started_at, cmd.ended_at) }}</template>
            </ResponsiveList>
        </div>

        <!-- ── Retention Tags ──────────────────────────────────────────────── -->
        <!-- Only present on a standalone retention job (type "retention",
             issue #130): one row per restic tag swept — one per policy
             attached to this job's destination, plus one per that policy's
             command sources. -->
        <div v-if="job?.retention_tags?.length" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.retentionTags') }}</p>
            <div class="border rounded-md overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{{ t('jobDetail.colTag') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colStatus') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colDuration') }}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        <TableRow v-for="tag in job.retention_tags" :key="tag.id">
                            <TableCell class="font-mono text-sm">{{ tag.tag }}</TableCell>
                            <TableCell>
                                <StatusBadge v-bind="jobBadge(tag.status)" />
                            </TableCell>
                            <TableCell class="text-sm font-mono text-muted-foreground">
                                {{ formatElapsed(tag.started_at, tag.ended_at) }}
                            </TableCell>
                        </TableRow>
                    </TableBody>
                </Table>
            </div>
        </div>

        <!-- ── Progress (shown during execution) ─────────────────────────── -->
        <div v-if="!loading && isRunning" class="flex flex-col gap-3">
            <div class="flex items-center justify-between">
                <p class="text-sm font-medium">{{ t('jobDetail.progress') }}</p>
                <div class="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <StatusDot status="running" decorative />
                    {{ t('jobDetail.live') }}
                </div>
            </div>
            <template v-if="progressData?.message_type === 'check_status'">
                <div class="flex items-center justify-between text-sm">
                    <span class="font-medium">{{ checkPhaseLabel(progressData.phase) }}</span>
                    <span v-if="progressData.total > 0" class="text-muted-foreground text-xs tabular-nums">
                        {{ Math.round(checkPercent(progressData.done, progressData.total)) }}%
                        - {{ progressData.done }} / {{ progressData.total }} {{ progressData.unit }}
                    </span>
                    <span v-else-if="progressData.done > 0" class="text-muted-foreground text-xs tabular-nums">
                        {{ progressData.done }} {{ progressData.unit }}
                    </span>
                </div>
                <Progress v-if="progressData.total > 0" :model-value="checkPercent(progressData.done, progressData.total)" />
            </template>
            <template v-else-if="progressData">
                <div class="flex items-center justify-between text-sm">
                    <span class="font-medium tabular-nums">{{ Math.round(progressPercent(progressData.percent_done)) }}%</span>
                    <span class="text-muted-foreground text-xs tabular-nums">
                        {{ formatBytes(progressData.bytes_done) }} / {{ formatBytes(progressData.total_bytes) }}
                        &mdash; {{ t('jobDetail.filesCount', { done: progressData.files_done, total: progressData.total_files }) }}
                    </span>
                </div>
                <Progress :model-value="progressPercent(progressData.percent_done)" />
            </template>
            <p v-else class="text-sm text-muted-foreground">{{ t('jobDetail.preparing') }}</p>
        </div>

        <!-- ── Logs ───────────────────────────────────────────────────────── -->
        <div class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.logs') }}</p>

            <!-- Loading skeleton -->
            <template v-if="loading">
                <div class="flex flex-col gap-2">
                    <Skeleton v-for="n in 4" :key="n" class="h-5 w-full" />
                </div>
            </template>

            <!-- Placeholder while job is running -->
            <div v-else-if="isRunning"
                class="border rounded-md p-8 text-center text-sm text-muted-foreground">
                {{ t('jobDetail.logsPending') }}
            </div>

            <!-- Log list after completion -->
            <template v-else>
                <div v-if="logs.length > 0"
                    class="border rounded-md bg-muted/30 font-mono text-xs overflow-y-auto max-h-[50vh] min-h-32 p-3 flex flex-col gap-1">
                    <div v-for="log in logs" :key="log.id" class="flex items-start gap-2">
                        <span class="text-muted-foreground shrink-0 pt-px">
                            {{ formatTime(log.timestamp, { seconds: true }) }}
                        </span>
                        <Badge :variant="logLevelVariant(log.level)" class="text-[10px] px-1 py-0 h-4 shrink-0">
                            {{ log.level.toUpperCase() }}
                        </Badge>
                        <span class="break-all leading-relaxed" :class="{
                            'text-destructive': log.level === 'error',
                            'text-status-warning': log.level === 'warn',
                        }">
                            {{ named(log.message) }}
                        </span>
                    </div>
                </div>
                <div v-else class="border rounded-md p-8 text-center text-sm text-muted-foreground">
                    {{ t('jobDetail.noLogs') }}
                </div>
            </template>
        </div>

    </div>
</template>