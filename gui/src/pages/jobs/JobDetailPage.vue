<script setup lang="ts">
import { ref, shallowRef, computed, onMounted, onUnmounted, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
    ArrowLeft,
    FileText,
    Server,
    CalendarClock,
    HardDrive,
    XCircle,
    Ban,
    Hourglass,
} from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import { useWebSocket, wsClient } from '@/services/websocket'
import { mergeJobLogs } from '@/lib/jobLogs'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Job, JobLog, JobProgress, JobStatus, JobStatusPayload, JobLogPayload, ResticProgressEvent, CheckProgressEvent } from '@/types'
import { jobBadge } from '@/lib/jobUtils'
import { createRateMeter, progressFromEvent } from '@/lib/jobProgress'
import { formatDateTime, formatElapsed, formatBytes } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import JobProgressPanel from '@/components/jobs/JobProgressPanel.vue'
import JobLogTail from '@/components/jobs/JobLogTail.vue'
import { formatParams } from '@/lib/repair'

// ---------------------------------------------------------------------------
// Route
// ---------------------------------------------------------------------------

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t } = useI18n()
const jobId = route.params.id as string

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const job = ref<Job | null>(null)
const logs = ref<JobLog[]>([])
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

// A clock for the elapsed time of a running job, ticking every second.
const now = shallowRef(Date.now())
useIntervalFn(() => { now.value = Date.now() }, 1_000)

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

// isRunning is true while the job has not yet reached a terminal state.
// Used to decide whether to subscribe to live WebSocket updates.
const isRunning = computed(() =>
    job.value?.status === 'running' || job.value?.status === 'pending' || job.value?.status === 'waiting',
)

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
        // Optimistic UI: status will be updated via WebSocket event
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('jobDetail.cancelFailed'))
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
        <div class="flex items-center justify-between">
            <div class="flex items-center gap-3">
                <Button variant="ghost" size="icon" :aria-label="t('jobDetail.backToJobs')" @click="router.push('/jobs')">
                    <ArrowLeft class="w-4 h-4" />
                </Button>
                <div>
                    <div class="flex items-center gap-2">
                        <h1 class="text-2xl font-semibold tracking-tight">{{ t('jobDetail.title') }}</h1>
                        <StatusBadge v-if="job" v-bind="jobBadge(job.status)" />
                    </div>
                    <p class="mt-0.5 text-xs text-muted-foreground font-mono">{{ jobId }}</p>
                </div>
            </div>
            <div class="flex items-center gap-2">
                <Button
                    v-if="!loading && isRunning && authStore.isAdmin"
                    variant="outline"
                    size="sm"
                    :disabled="cancelling"
                    class="gap-1.5 text-destructive border-destructive/40 hover:bg-destructive/10"
                    @click="cancelJob"
                >
                    <XCircle class="w-3.5 h-3.5" />
                    {{ cancelling ? t('jobDetail.cancelling') : t('jobDetail.cancelJob') }}
                </Button>
                <RefreshButton live :loading="loading" :refresh="fetchJob" />
            </div>
        </div>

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
                    <span>{{ formatElapsed(job?.started_at, job?.ended_at, now) }}</span>
                </div>
            </div>

        </div>

        <!-- Repair parameters and requester (ADR 0026) -->
        <div v-if="!loading && job && (job.params || job.requested_by)"
            class="border rounded-md p-4 flex flex-col gap-1 text-sm" data-testid="job-params">
            <i18n-t v-if="job.requested_by" keypath="jobDetail.startedBy" tag="p" scope="global" class="text-muted-foreground">
                <template #user><span class="text-foreground">{{ job.requested_by }}</span></template>
            </i18n-t>
            <p v-for="line in (job.params ? formatParams(job.params) : [])" :key="line" class="font-mono text-xs">
                {{ line }}
            </p>
        </div>

        <!-- Started / Finished timestamps (full width, subtle) -->
        <div v-if="!loading && job" class="flex items-center gap-6 text-sm text-muted-foreground -mt-2">
            <span>{{ t('jobDetail.started') }} <span class="text-foreground">{{ formatDateTime(job.started_at) }}</span></span>
            <span>{{ t('jobDetail.finished') }} <span class="text-foreground">{{ formatDateTime(job.ended_at) }}</span></span>
        </div>

        <!-- Error message (only for failed jobs) -->
        <Alert v-if="!loading && job?.status === 'failed' && job.error" variant="destructive">
            <XCircle class="w-4 h-4" />
            <AlertDescription>{{ job.error }}</AlertDescription>
        </Alert>
        <Alert v-if="!loading && job?.status === 'cancelled'">
            <Ban class="w-4 h-4" />
            <AlertDescription>{{ job.error || t('jobDetail.cancelledMessage') }}</AlertDescription>
        </Alert>

        <!-- ── Progress (while the job runs: destinations in the order written) ── -->
        <JobProgressPanel v-if="!loading && job && isRunning" :job="job" :progress="progress"
            :current-files="currentFiles" :error-count="errorCount" :check-counts="checkCounts" :rate="rate" />

        <!-- ── Destinations ────────────────────────────────────────────────── -->
        <div v-else-if="job?.type !== 'restore'" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.destinations') }}</p>
            <div class="border rounded-md overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{{ t('jobDetail.colDestination') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colStatus') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colAdded') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colDuration') }}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>

                        <!-- Loading skeletons -->
                        <template v-if="loading">
                            <TableRow v-for="n in 5" :key="n">
                                <TableCell v-for="col in 4" :key="col">
                                    <Skeleton class="w-full h-4" />
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Empty state -->
                        <template v-else-if="!job?.destinations?.length">
                            <TableRow>
                                <TableCell colspan="7">
                                    <div class="flex flex-col items-center justify-center gap-3 py-10 text-center">
                                        <div class="p-4 rounded-full bg-muted">
                                            <HardDrive class="w-10 h-10 text-muted-foreground" />
                                        </div>
                                        <div>
                                            <p class="font-medium">{{ t('jobDetail.noDestinationData') }}</p>
                                            <p class="mt-1 text-sm text-muted-foreground">
                                                {{ t('jobDetail.noDestinationDataDetail') }}
                                            </p>
                                        </div>
                                    </div>
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Data rows -->
                        <template v-else>
                            <TableRow v-for="dest in job.destinations" :key="dest.id">
                                <TableCell class="font-medium">{{ dest.destination_name }}</TableCell>
                                <TableCell>
                                    <StatusBadge v-bind="jobBadge(dest.status)" />
                                    <!-- Why a destination was skipped or failed (e.g. busy gate, issue #290) -->
                                    <p v-if="dest.error" class="mt-1 max-w-md text-xs text-muted-foreground whitespace-normal">
                                        {{ dest.error }}
                                    </p>
                                </TableCell>
                                <TableCell class="text-sm font-mono text-muted-foreground">
                                    {{ formatBytes(dest.size_bytes) }}
                                </TableCell>
                                <TableCell class="text-sm font-mono text-muted-foreground">
                                    {{ formatElapsed(dest.started_at, dest.ended_at) }}
                                </TableCell>
                            </TableRow>
                        </template>

                    </TableBody>
                </Table>
            </div>
        </div>

        <!-- ── Command Sources ──────────────────────────────────────────────── -->
        <!-- Only shown when the policy actually has command-type sources — most
             jobs have none, so unlike Destinations there is no empty state. -->
        <div v-if="job?.command_sources?.length" class="flex flex-col gap-3">
            <p class="text-sm font-medium">{{ t('jobDetail.commandSources') }}</p>
            <div class="border rounded-md overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{{ t('jobDetail.colDestination') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colSource') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colStatus') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colAdded') }}</TableHead>
                            <TableHead>{{ t('jobDetail.colDuration') }}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        <TableRow v-for="cmd in job.command_sources" :key="cmd.id">
                            <TableCell class="font-medium">{{ cmd.destination_name }}</TableCell>
                            <TableCell class="font-mono text-sm">{{ cmd.source_name }}</TableCell>
                            <TableCell>
                                <StatusBadge v-bind="jobBadge(cmd.status)" />
                            </TableCell>
                            <TableCell class="text-sm font-mono text-muted-foreground">
                                {{ formatBytes(cmd.size_bytes) }}
                            </TableCell>
                            <TableCell class="text-sm font-mono text-muted-foreground">
                                {{ formatElapsed(cmd.started_at, cmd.ended_at) }}
                            </TableCell>
                        </TableRow>
                    </TableBody>
                </Table>
            </div>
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

        <!-- ── Log (live while the job runs) ───────────────────────────────── -->
        <JobLogTail :logs="logs" :live="isRunning" :loading="loading" />

    </div>
</template>