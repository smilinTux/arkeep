<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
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
import { Skeleton } from '@/components/ui/skeleton'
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
import { useWebSocket, wsClient } from '@/services/websocket'
import { mergeJobLogs } from '@/lib/jobLogs'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Job, JobLog, JobProgress, JobStatus, JobStatusPayload, JobLogPayload, ResticProgressEvent, CheckProgressEvent, RepairParams } from '@/types'
import { destinationFailureSummary, isPartial, jobBadge, destinationNames, withDestinationNames } from '@/lib/jobUtils'
import { createRateMeter, progressFromEvent } from '@/lib/jobProgress'
import { describeMessage } from '@/lib/errors'
import ErrorDetails from '@/components/shared/ErrorDetails.vue'
import { formatDateTime, formatBytes } from '@/lib/format'
import LiveDuration from '@/components/shared/LiveDuration.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import JobProgressPanel from '@/components/jobs/JobProgressPanel.vue'
import JobLogTail from '@/components/jobs/JobLogTail.vue'
import { formatParams } from '@/lib/repair'
import { checkParamsLabel } from '@/lib/check'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import type { PageAction } from '@/components/shared/pageActions'
import { toast } from '@/composables/useToast'
import { formatRestoreParams, isRestoreParams } from '@/lib/restore'
import { restoreTestAmount, restoreTestBadge, restoreTestParamsLabel, restoreTestProblems } from '@/lib/restoreTest'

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
    { key: 'added', label: job.value?.type === 'restore_test' ? t('jobDetail.colTested') : t('jobDetail.colAdded'), class: 'text-sm font-mono text-muted-foreground' },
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
// The log with destination IDs replaced by their names.
const namedLogs = computed(() => logs.value.map((l) => ({ ...l, message: named(l.message) })))
const loading = ref(true)
const error = ref<string | null>(null)

// progress is the last progress of the job (from the API on load, then from
// each restic event of its log stream); lastEvent the event itself, for what
// only the live stream carries (the files being read, the check counts).
const progress = ref<JobProgress | null>(null)
const lastEvent = ref<ResticProgressEvent | CheckProgressEvent | null>(null)
const rate = ref<number | null>(null)
const rateMeter = createRateMeter()
const cancelling = ref(false)

// Terminal job states. Once the job reaches one of these, an in-flight fetch
// started while it was still running must not revert it back to a live state.
const TERMINAL: JobStatus[] = ['succeeded', 'failed', 'cancelled', 'interrupted']

// LOG_SYNC_MS is how often the stored log is fetched again while the job
// runs, LOG_FINAL_FETCH_MS how long after the end it is fetched once more:
// the server stores log lines within a few seconds (see fetchLogs).
const LOG_SYNC_MS = 5_000
const LOG_FINAL_FETCH_MS = 3_000
let unmounted = false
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
    try {
        const res = await api<ApiResponse<Job>>(`/api/v1/jobs/${jobId}`)
        // Guard against a stale response: if a terminal WS status already
        // arrived, this GET may have been issued before the job finished and
        // would otherwise revert the badge to "running".
        if (terminalSeen.value && !TERMINAL.includes(res.data.status)) return
        if (TERMINAL.includes(res.data.status)) terminalSeen.value = true
        job.value = res.data

        // The server keeps the last progress of a running job: show it until
        // the next live event, so a reload does not start from nothing.
        if (res.data.progress && !progress.value) {
            progress.value = res.data.progress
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

// refreshJobMeta fetches only the job metadata and destinations, for the
// status updates; the log has its own fetches (see fetchLogs).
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

// fetchLogs loads the stored log and merges it with the lines shown: it fills
// in the lines this page missed live (sent before it subscribed, or while the
// socket reopened) and keeps the live lines the server has not stored yet.
async function fetchLogs() {
    try {
        const res = await api<ApiResponse<JobLog[]>>(`/api/v1/jobs/${jobId}/logs`)
        logs.value = mergeJobLogs(res.data.filter(l => !isResticJson(l.message)), logs.value)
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

// replacesProgress reports whether ev should replace the progress shown. A
// check starts each phase from zero, and each destination (or command source)
// of a backup starts its own count, so those always do; within one, a
// backup's percent_done only moves forward (events may arrive out of order
// after a reconnect).
function replacesProgress(ev: ResticProgressEvent | CheckProgressEvent): boolean {
    const shown = progress.value
    if (ev.message_type === 'check_status' || !shown || shown.phase) return true
    if ((ev.destination_id ?? '') !== (shown.destination_id ?? '') || (ev.source ?? '') !== (shown.source ?? '')) return true
    return ev.percent_done >= shown.percent_done
}

// tryParseProgress returns the ResticProgressEvent of a backup's status
// event, and the CheckProgressEvent of an integrity check. A summary only
// ends a destination: its result arrives with the job's next refresh.
function tryParseProgress(msg: string): ResticProgressEvent | CheckProgressEvent | null {
    try {
        const parsed = JSON.parse(msg)
        if (parsed.message_type === 'status') {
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
            const ev = tryParseProgress(p.message)
            if (ev && replacesProgress(ev)) {
                const next = progressFromEvent(ev)
                if (next.destination_id !== progress.value?.destination_id || next.source !== progress.value?.source) {
                    rateMeter.reset()
                }
                progress.value = next
                lastEvent.value = ev
                rate.value = ev.message_type === 'status' ? rateMeter.push(ev.bytes_done, Date.now()) : null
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

        // Once the job reaches a terminal state, refresh the job metadata
        // (status, destinations, timestamps) and the log. The server stores
        // the last lines when the agent's log stream ends, which can be a
        // moment after the status, so the log is fetched again shortly after;
        // fetchLogs merges, so live lines not stored yet are kept.
        if (TERMINAL.includes(p.status as JobStatus)) {
            terminalSeen.value = true
            refreshJobMeta()
            fetchLogs()
            setTimeout(() => { if (!unmounted) fetchLogs() }, LOG_FINAL_FETCH_MS)
        }
    }
})

// ---------------------------------------------------------------------------
// Mount
// ---------------------------------------------------------------------------

onMounted(fetchJob)

// While the job runs, the stored log is fetched again every few seconds and
// whenever the socket comes back: live lines sent before this page
// subscribed, or while the socket reopened to add the job's topic, are
// otherwise lost (e.g. a page opened from the Run Now toast).
const { pause: pauseLogSync, resume: resumeLogSync } = useIntervalFn(() => { fetchLogs() }, LOG_SYNC_MS, { immediate: false })
watch(() => !!job.value && isRunning.value && !terminalSeen.value, (live) => {
    if (live) resumeLogSync()
    else pauseLogSync()
}, { immediate: true })
const stopReconnect = wsClient.onReconnect(() => { fetchLogs() })
onUnmounted(() => {
    unmounted = true
    stopReconnect()
})

// Refresh the job's metadata when it changes on the server (destinations
// finishing, a cancel, an interruption), or when the socket comes back. Only
// the metadata: the log is kept in step by the fetches above.
useLiveRefresh((c) => c.type === 'jobs' && (c.id === jobId || c.id === ''), () => refreshJobMeta())

// What only the live stream tells: the files restic reads now, how many it
// could not read, and the item counts of a check phase.
const currentFiles = computed(() => (lastEvent.value?.message_type === 'status' ? lastEvent.value.current_files ?? [] : []))
const errorCount = computed(() => (lastEvent.value?.message_type === 'status' ? lastEvent.value.error_count ?? 0 : 0))
const checkCounts = computed(() => {
    const ev = lastEvent.value
    return ev?.message_type === 'check_status' ? { done: ev.done, total: ev.total, unit: ev.unit } : null
})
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
                    <LiveDuration :started-at="job?.started_at" :ended-at="job?.ended_at" :live="isRunning" />
                </div>
            </div>

        </div>

        <!-- Repair, check, restore or restore test parameters and requester (ADR 0026) -->
        <div v-if="!loading && job && (job.params || job.requested_by)"
            class="border rounded-md p-4 flex flex-col gap-1 text-sm" data-testid="job-params">
            <i18n-t v-if="job.requested_by" keypath="jobDetail.startedBy" tag="p" scope="global" class="text-muted-foreground">
                <template #user><span class="text-foreground">{{ job.requested_by }}</span></template>
            </i18n-t>
            <p v-if="job.type === 'check' && checkParamsLabel(job)" class="text-xs">{{ checkParamsLabel(job) }}</p>
            <p v-if="restoreTestParamsLabel(job)" class="text-xs">
                <span class="text-muted-foreground">{{ t('jobDetail.restoreTest') }}</span> {{ restoreTestParamsLabel(job) }}
            </p>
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

        <!-- ── Progress (while the job runs: destinations in the order written) ── -->
        <JobProgressPanel v-if="!loading && job && isRunning" :job="job" :progress="progress"
            :current-files="currentFiles" :error-count="errorCount" :check-counts="checkCounts" :rate="rate" />

        <!-- ── Destinations ────────────────────────────────────────────────── -->
        <div v-else-if="job?.type !== 'restore'" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.destinations') }}</p>
            <!-- Why a destination was skipped or failed (e.g. busy gate, issue #290) shows under its row -->
            <ResponsiveList :items="job?.destinations ?? []" :columns="destinationColumns" :loading="loading"
                :label="t('jobDetail.destinations')" :expanded="(dest) => !!dest.error">
                <template #destination="{ item: dest }">{{ dest.destination_name }}</template>
                <template #status="{ item: dest }">
                    <StatusBadge v-bind="dest.restore_test ? restoreTestBadge(dest.restore_test.status) : jobBadge(dest.status)" />
                </template>
                <template #added="{ item: dest }">
                    <template v-if="job?.type !== 'restore_test'">{{ formatBytes(dest.size_bytes) }}</template>
                    <template v-else-if="dest.restore_test">{{ restoreTestAmount(dest.restore_test) }}</template>
                </template>
                <template #duration="{ item: dest }"><LiveDuration :started-at="dest.started_at" :ended-at="dest.ended_at" :live="isRunning" /></template>
                <template #detail="{ item: dest }">
                    <div class="flex flex-col gap-1 px-3 py-2 text-xs">
                        <!-- A restore test reports one line per snapshot -->
                        <template v-if="dest.restore_test">
                            <p v-for="line in restoreTestProblems(named(dest.error))" :key="line" data-testid="restore-test-problem"
                                class="text-muted-foreground wrap-anywhere">{{ line }}</p>
                        </template>
                        <template v-else-if="describeMessage(dest.error).kind">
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
                <template #duration="{ item: cmd }"><LiveDuration :started-at="cmd.started_at" :ended-at="cmd.ended_at" :live="isRunning" /></template>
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
                                <LiveDuration :started-at="tag.started_at" :ended-at="tag.ended_at" :live="isRunning" />
                            </TableCell>
                        </TableRow>
                    </TableBody>
                </Table>
            </div>
        </div>

        <!-- ── Log (live while the job runs) ───────────────────────────────── -->
        <JobLogTail :logs="namedLogs" :live="isRunning" :loading="loading" />

    </div>
</template>