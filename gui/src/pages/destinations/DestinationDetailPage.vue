<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
import {
    AlertDialog,
    AlertDialogAction,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
    RefreshCw,
    PencilLine,
    Trash2,
    Play,
    CalendarClock,
    AlertTriangle,
    RefreshCcw,
    ShieldCheck,
    DatabaseBackup,
} from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import type { PageAction } from '@/components/shared/pageActions'
import { usePageTitle } from '@/composables/usePageTitle'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import type { Destination, Job, ApiResponse, SyncDestinationResponse, TriggerResponse } from '@/types'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { formatDateTime, formatBytes } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { checkStatus } from '@/lib/status'
import { summariseSync } from '@/lib/syncSummary'
import { lockExplanation, lockLabel } from '@/lib/destinationLocks'
import { scheduleLabel } from '@/lib/cron'
import DestinationSheet from '@/components/destinations/DestinationSheet.vue'
import DestinationRepairSection from '@/components/destinations/DestinationRepairSection.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { toast } from '@/composables/useToast'

defineOptions({ inheritAttrs: false })

// ---------------------------------------------------------------------------
// Route / Router
// ---------------------------------------------------------------------------

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t, te } = useI18n()
const destinationId = route.params.id as string

// ---------------------------------------------------------------------------
// State — destination
// ---------------------------------------------------------------------------

const destination = ref<Destination | null>(null)

usePageTitle(() => destination.value?.name)

// Header actions: what runs on the repository first, then editing; starting
// a new repository and deleting stay in the overflow menu.
const headerActions = computed<PageAction[]>(() => {
    const d = destination.value
    const admin = authStore.isAdmin
    if (!d || loading.value) return []
    return [
        { key: 'run-retention', label: t('destinationDetail.runRetentionNow'), icon: Play, busy: triggerLoading.value,
            hidden: !admin || !d.retention_enabled || d.append_only, onSelect: triggerRetention },
        { key: 'run-check', label: t('destinationDetail.runCheckNow'), icon: ShieldCheck, busy: checkLoading.value,
            hidden: !admin || !d.retention_agent_id, onSelect: triggerCheck },
        { key: 'sync-snapshots', label: t('destinationDetail.syncSnapshots'), icon: RefreshCcw, busy: syncLoading.value,
            hidden: !admin, onSelect: syncSnapshots },
        { key: 'edit', label: t('common.edit'), icon: PencilLine, hidden: !admin, onSelect: () => { editSheetOpen.value = true } },
        { key: 'reset-repository', label: t('destinationDetail.newRepository'), icon: DatabaseBackup, kind: 'menu',
            hidden: !admin || !d.repo_initialized_at, onSelect: () => { resetRepoDialogOpen.value = true } },
        { key: 'delete', label: t('common.delete'), icon: Trash2, kind: 'destructive', hidden: !admin,
            onSelect: () => { deleteDialogOpen.value = true } },
    ]
})
const loading = ref(true)
const error = ref<string | null>(null)

// ---------------------------------------------------------------------------
// State — jobs (retention runs + backups touching this destination)
// ---------------------------------------------------------------------------

interface JobListResponse { items: Job[]; total: number }

const jobs = ref<Job[]>([])
const jobsLoading = ref(true)

// ---------------------------------------------------------------------------
// Edit / Delete / Trigger
// ---------------------------------------------------------------------------

const editSheetOpen = ref(false)
const deleteDialogOpen = ref(false)
const deleteLoading = ref(false)
const triggerLoading = ref(false)
const checkLoading = ref(false)
const syncLoading = ref(false)
const resetRepoDialogOpen = ref(false)
const resetRepoLoading = ref(false)

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

async function fetchDestination({ quiet = false }: FetchOptions = {}) {
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const res = await api<ApiResponse<Destination>>(`/api/v1/destinations/${destinationId}`)
        destination.value = res.data
        error.value = null
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

// refreshDestination reloads the destination without the loading state, so
// the sections stay mounted: the repair section keeps following its job.
async function refreshDestination() {
    try {
        const res = await api<ApiResponse<Destination>>(`/api/v1/destinations/${destinationId}`)
        destination.value = res.data
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.loadFailed'))
    }
}

function onRepairChanged() {
    refreshDestination()
    fetchJobs()
}

async function fetchJobs({ quiet = false }: FetchOptions = {}) {
    if (!quiet) jobsLoading.value = true
    try {
        const res = await api<ApiResponse<JobListResponse>>(
            `/api/v1/jobs?destination_id=${destinationId}&limit=10&offset=0`
        )
        jobs.value = res.data.items
    } catch {
        // Non-fatal — jobs section stays empty
    } finally {
        if (!quiet) jobsLoading.value = false
    }
}

// refreshAll reloads the destination and its latest jobs.
function refreshAll(options: FetchOptions = {}) {
    return Promise.all([fetchDestination(options), fetchJobs(options)])
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

// The follow-up link of a toast about a job just started.
function viewJob(jobId: string) {
    return { label: t('toast.viewJob'), to: { name: 'job-detail', params: { id: jobId } } }
}

async function triggerRetention() {
    triggerLoading.value = true
    try {
        const res = await api<ApiResponse<TriggerResponse>>(`/api/v1/destinations/${destinationId}/trigger-retention`, { method: 'POST' })
        toast.success(t('toast.retentionStarted', { name: destination.value?.name ?? '' }), { action: viewJob(res.data.job_id) })
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        toast.error(e, t('destinationDetail.triggerRetentionFailed'))
    } finally {
        triggerLoading.value = false
    }
}

// triggerCheck runs the destination's integrity check now (issue #307). Works
// even when scheduled checks are off: it only needs the maintenance agent.
async function triggerCheck() {
    checkLoading.value = true
    try {
        const res = await api<ApiResponse<TriggerResponse>>(`/api/v1/destinations/${destinationId}/trigger-check`, { method: 'POST' })
        toast.success(t('toast.checkStarted', { name: destination.value?.name ?? '' }), { action: viewJob(res.data.job_id) })
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        toast.error(e, t('destinationDetail.triggerCheckFailed'))
    } finally {
        checkLoading.value = false
    }
}

// syncSnapshots re-reads the repository so snapshots pruned or added outside
// Arkeep are reflected in the snapshot list (issue #288).
async function syncSnapshots() {
    syncLoading.value = true
    try {
        const res = await api<ApiResponse<SyncDestinationResponse>>(
            `/api/v1/destinations/${destinationId}/sync`, { method: 'POST' })
        toast.success(t('toast.snapshotsSynced'), { description: summariseSync([res.data]) })
        fetchDestination()
    } catch (e: any) {
        toast.error(e, t('destinationDetail.syncFailed'))
    } finally {
        syncLoading.value = false
    }
}

// confirmResetRepository forgets that the repository existed, so the next
// backup creates a new one: for storage replaced on purpose. Until then a
// missing repository fails backups instead of being recreated empty.
async function confirmResetRepository() {
    resetRepoLoading.value = true
    try {
        const res = await api<ApiResponse<Destination>>(
            `/api/v1/destinations/${destinationId}/reset-repository`, { method: 'POST' })
        destination.value = res.data
        toast.success(t('toast.newRepository', { name: res.data.name }))
    } catch (e: any) {
        toast.error(e, t('destinationDetail.resetFailed'))
    } finally {
        resetRepoLoading.value = false
        resetRepoDialogOpen.value = false
    }
}

async function confirmDelete() {
    deleteLoading.value = true
    try {
        await api(`/api/v1/destinations/${destinationId}`, { method: 'DELETE' })
        toast.success(t('toast.deleted', { name: destination.value?.name ?? '' }))
        router.push('/destinations')
    } catch (e: any) {
        toast.error(e, t('destinationDetail.deleteFailed'))
    } finally {
        deleteLoading.value = false
        deleteDialogOpen.value = false
    }
}

function onSaved() {
    fetchDestination()
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function typeLabel(type: string): string {
    const key = `destinations.type.${type}`
    return te(key) ? t(key) : type
}

function checkModeLabel(d: Destination): string {
    switch (d.check_mode) {
        case 'structure': return t('destinationDetail.checkStructure')
        case 'full': return t('destinationDetail.checkFull')
        default: return t('destinationDetail.checkSubset', { percent: d.check_subset_percent })
    }
}

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(() => Promise.all([fetchDestination(), fetchJobs()]))

// Refresh the recent jobs in place when a job is created or changes on the
// server.
useLiveRefresh('jobs', fetchJobs)

// Refresh the destination in place when it changes on the server, or a job
// does: the jobs holding it (locks) are released by the job's own writes.
useLiveRefresh((c) => c.type === 'jobs' || (c.type === 'destinations' && (c.id === destinationId || c.id === '')), fetchDestination)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- ── Header ─────────────────────────────────────────────────────── -->
        <PageHeader :title="destination?.name" :loading="loading" back="/destinations"
            :back-label="t('destinationDetail.backToDestinations')" :actions="headerActions">
            <template v-if="destination" #status>
                <StatusBadge v-if="!destination.enabled" status="idle" :label="t('common.disabled')" />
                <Badge v-if="destination.append_only" variant="outline">{{ t('destinations.appendOnly') }}</Badge>
                <StatusBadge v-if="destination.maintenance" status="warning"
                :label="t('destinationDetail.inMaintenance')" />
                <Badge v-if="destination.locks.length" variant="outline">{{ lockLabel(destination.locks) }}</Badge>
                <StatusBadge v-if="destination.retention_needs_review" status="warning"
                :label="t('destinations.retentionNeedsReview')" />
            </template>
            <template v-if="destination" #description>
                    <i18n-t keypath="destinationDetail.type" scope="global">
                        <template #type><span class="font-medium text-foreground uppercase">{{ typeLabel(destination.type) }}</span></template>
                    </i18n-t>
                    <span v-if="destination.policy_count > 0">
                        · {{ t('destinationDetail.usedBy', destination.policy_count, { named: { n: destination.policy_count } }) }}
                    </span>
                    <span v-if="destination.locks.length">
                        · {{ t('destinationDetail.inUseSince', { since: formatDateTime(destination.locks[0].since) }) }}
                        <template v-for="(lock, i) in destination.locks" :key="lock.job_id">
                            <template v-if="i > 0">{{ t('common.listSeparator') }}</template>
                            <RouterLink :to="{ name: 'job-detail', params: { id: lock.job_id } }"
                                class="underline underline-offset-4 hover:text-foreground">
                                {{ destination.locks.length === 1 ? t('destinationDetail.thisJob') : t('destinationDetail.jobNumber', { n: i + 1 }) }}
                            </RouterLink>
                        </template>
                        — {{ lockExplanation(destination.locks) }}
                    </span>
            </template>
            <template v-if="!loading && destination" #extra>
                <RefreshButton live :loading="loading" :refresh="refreshAll" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- ── Info cards ──────────────────────────────────────────────────── -->
        <div v-if="loading" class="grid grid-cols-2 gap-4 sm:grid-cols-3">
            <div v-for="n in 3" :key="n" class="p-4 border rounded-md">
                <Skeleton class="w-16 h-3 mb-2" />
                <Skeleton class="w-24 h-4" />
            </div>
        </div>
        <div v-else-if="destination" class="grid grid-cols-2 gap-4 sm:grid-cols-3">
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('destinationDetail.repoSize') }}</p>
                <p class="text-sm font-medium">{{ formatBytes(destination.repo_size_bytes) }}</p>
            </div>
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('destinationDetail.retentionSchedule') }}</p>
                <p class="text-sm font-mono font-medium" :title="destination.retention_schedule">
                    {{ destination.append_only || !destination.retention_enabled ? '—' : (scheduleLabel(destination.retention_schedule) || t('destinationDetail.notScheduled')) }}
                </p>
            </div>
            <div class="p-4 border rounded-md">
                <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('destinationDetail.created') }}</p>
                <p class="text-sm font-medium">{{ formatDateTime(destination.created_at) }}</p>
            </div>
        </div>

        <!-- ── Retention ───────────────────────────────────────────────────── -->
        <div v-if="!loading && destination" class="border rounded-md p-4 flex flex-col gap-3">
            <h2 class="text-sm font-semibold">{{ t('destinationDetail.retention') }}</h2>

            <Alert v-if="destination.append_only">
                <AlertDescription class="text-sm text-muted-foreground">
                    {{ t('destinationDetail.appendOnlyWarning') }}
                </AlertDescription>
            </Alert>

            <template v-else-if="destination.retention_needs_review">
                <Alert variant="destructive">
                    <AlertTriangle class="h-4 w-4" />
                    <AlertDescription class="text-xs">
                        {{ t('destinationDetail.needsReviewWarning') }}
                    </AlertDescription>
                </Alert>
                <Button v-if="authStore.isAdmin" variant="outline" size="sm" class="self-start" @click="editSheetOpen = true">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.configureRetention') }}
                </Button>
            </template>

            <template v-else-if="!destination.retention_enabled">
                <p class="text-sm text-muted-foreground">{{ t('destinationDetail.retentionNotConfigured') }}</p>
            </template>

            <template v-else>
                <div class="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionLast') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_last }}</span>
                    </div>
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionHourly') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_hourly }}</span>
                    </div>
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionDaily') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_daily }}</span>
                    </div>
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionWeekly') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_weekly }}</span>
                    </div>
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionMonthly') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_monthly }}</span>
                    </div>
                    <div class="flex items-center justify-between">
                        <span class="text-xs text-muted-foreground">{{ t('destinationDetail.retentionYearly') }}</span>
                        <span class="text-sm font-mono font-medium">{{ destination.retention_yearly }}</span>
                    </div>
                </div>
                <p class="text-xs text-muted-foreground">
                    <i18n-t keypath="destinationDetail.agent" scope="global">
                        <template #name><span class="font-medium text-foreground">{{ destination.retention_agent_name || '—' }}</span></template>
                    </i18n-t>
                </p>
            </template>
        </div>
        <div v-else-if="loading" class="border rounded-md p-4 flex flex-col gap-3">
            <Skeleton class="w-24 h-4" />
            <Skeleton class="w-full h-8" />
        </div>

        <!-- ── Integrity check (issue #307) ────────────────────────────────── -->
        <div v-if="!loading && destination" class="border rounded-md p-4 flex flex-col gap-3">
            <h2 class="text-sm font-semibold">{{ t('destinationDetail.integrityCheck') }}</h2>

            <p v-if="!destination.check_enabled" class="text-sm text-muted-foreground">
                {{ t('destinationDetail.checksDisabled') }}
            </p>
            <div v-else class="grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2">
                <div class="flex items-center justify-between">
                    <span class="text-xs text-muted-foreground">{{ t('destinationDetail.depth') }}</span>
                    <span class="text-sm font-medium">{{ checkModeLabel(destination) }}</span>
                </div>
                <div class="flex items-center justify-between">
                    <span class="text-xs text-muted-foreground">{{ t('destinationDetail.schedule') }}</span>
                    <span class="text-sm font-mono font-medium" :title="destination.check_schedule">{{ scheduleLabel(destination.check_schedule) || t('destinationDetail.notScheduled') }}</span>
                </div>
            </div>

            <div class="flex items-center gap-2 text-sm">
                <span class="text-xs text-muted-foreground">{{ t('destinationDetail.lastCheck') }}</span>
                <template v-if="destination.last_check_status">
                    <StatusBadge :status="checkStatus(destination.last_check_status)"
                        :label="destination.last_check_status === 'succeeded' ? t('destinationDetail.passed') : t('destinationDetail.failed')" />
                    <span class="text-muted-foreground"><TimeAgo :value="destination.last_check_at" /></span>
                    <RouterLink v-if="destination.last_check_job_id"
                        :to="{ name: 'job-detail', params: { id: destination.last_check_job_id } }"
                        class="text-xs underline underline-offset-4 text-muted-foreground hover:text-foreground">
                        {{ t('destinationDetail.viewJob') }}
                    </RouterLink>
                </template>
                <span v-else class="text-muted-foreground">{{ t('destinationDetail.neverRun') }}</span>
            </div>

            <p v-if="destination.check_enabled && !destination.retention_agent_id" class="text-xs text-destructive">
                {{ t('destinationDetail.noMaintenanceAgent') }}
            </p>
        </div>

        <!-- ── Maintenance & repair (ADR 0026) ─────────────────────────────── -->
        <DestinationRepairSection v-if="!loading && destination && authStore.isAdmin"
            :destination="destination" @changed="onRepairChanged" />

        <!-- ── Recent Jobs (backups + retention runs) ─────────────────────── -->
        <div class="flex flex-col gap-3">
            <div class="flex items-center justify-between">
                <h2 class="text-sm font-semibold">{{ t('destinationDetail.recentJobs') }}</h2>
                <Button variant="ghost" size="icon" class="w-7 h-7" :disabled="jobsLoading" @click="fetchJobs">
                    <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': jobsLoading }" />
                </Button>
            </div>

            <div class="border rounded-md">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{{ t('destinationDetail.colType') }}</TableHead>
                            <TableHead>{{ t('destinationDetail.colStatus') }}</TableHead>
                            <TableHead>{{ t('destinationDetail.colStarted') }}</TableHead>
                            <TableHead>{{ t('destinationDetail.colFinished') }}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        <!-- Loading -->
                        <template v-if="jobsLoading">
                            <TableRow v-for="n in 3" :key="n">
                                <TableCell v-for="col in 4" :key="col">
                                    <Skeleton class="w-full h-4" />
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Empty -->
                        <template v-else-if="jobs.length === 0">
                            <TableRow>
                                <TableCell colspan="4">
                                    <div class="flex flex-col items-center justify-center gap-3 py-12 text-center">
                                        <div class="p-3 rounded-full bg-muted">
                                            <CalendarClock class="w-6 h-6 text-muted-foreground" />
                                        </div>
                                        <div>
                                            <p class="font-medium text-sm">{{ t('destinationDetail.noJobs') }}</p>
                                            <p class="mt-1 text-xs text-muted-foreground">
                                                {{ t('destinationDetail.noJobsDetail') }}
                                            </p>
                                        </div>
                                    </div>
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Rows -->
                        <template v-else>
                            <TableRow v-for="job in jobs" :key="job.id" class="cursor-pointer"
                                @click="router.push(`/jobs/${job.id}`)">
                                <TableCell class="text-sm text-muted-foreground">{{ jobTypeLabel(job.type) }}</TableCell>
                                <TableCell>
                                    <StatusBadge v-bind="jobBadge(job.status)" />
                                </TableCell>
                                <TableCell class="text-sm text-muted-foreground">
                                    <TimeAgo :value="job.started_at" />
                                </TableCell>
                                <TableCell class="text-sm text-muted-foreground">
                                    <TimeAgo :value="job.ended_at" />
                                </TableCell>
                            </TableRow>
                        </template>
                    </TableBody>
                </Table>
                <div class="flex justify-end px-4 py-2 border-t">
                    <RouterLink
                        :to="{ name: 'jobs', query: { destination_id: destinationId } }"
                        class="text-sm text-muted-foreground hover:text-foreground transition-colors"
                    >
                        {{ t('destinationDetail.viewAllJobs') }}
                    </RouterLink>
                </div>
            </div>
        </div>

    </div>

    <!-- Edit sheet -->
    <DestinationSheet v-if="destination" :destination="destination" :open="editSheetOpen"
        @update:open="editSheetOpen = $event" @saved="onSaved" />

    <!-- New repository dialog -->
    <AlertDialog :open="resetRepoDialogOpen" @update:open="resetRepoDialogOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('destinationDetail.resetTitle') }}</AlertDialogTitle>
                <AlertDialogDescription>
                    <span v-if="destination">
                        {{ t('destinationDetail.resetBody', { name: destination.name }) }}
                    </span>
                </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel :disabled="resetRepoLoading">{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction data-testid="confirm-reset-repository" :disabled="resetRepoLoading"
                    @click="confirmResetRepository">
                    {{ resetRepoLoading ? t('destinationDetail.resetting') : t('destinationDetail.startNewRepository') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>

    <!-- Delete dialog -->
    <AlertDialog :open="deleteDialogOpen" @update:open="deleteDialogOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('destinations.deleteTitle') }}</AlertDialogTitle>
                <AlertDialogDescription>
                    <span v-if="destination">
                        {{ t('destinations.deleteBody', { name: destination.name }) }}
                    </span>
                </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel :disabled="deleteLoading">{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                    :disabled="deleteLoading" @click="confirmDelete">
                    {{ deleteLoading ? t('destinations.deleting') : t('common.delete') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>
</template>
