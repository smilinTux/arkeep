<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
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
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
    ArrowLeft,
    PencilLine,
    Trash2,
    Play,
    Loader2,
    RefreshCcw,
    ShieldCheck,
    ShieldAlert,
    DatabaseBackup,
    LayoutDashboard,
    Archive,
    CalendarClock,
    Settings2,
    ListChecks,
} from '@lucide/vue'
import { Tabs, TabsContent } from '@/components/ui/tabs'
import PageTabsList from '@/components/shared/PageTabsList.vue'
import type { PageTab } from '@/lib/pageTabs'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import type { Destination, Job, ApiResponse, Snapshot, SyncDestinationResponse } from '@/types'
import { formatDateTime } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { summariseSync } from '@/lib/syncSummary'
import { lockExplanation, lockLabel } from '@/lib/destinationLocks'
import DestinationSheet from '@/components/destinations/DestinationSheet.vue'
import { useTabQuery } from '@/composables/useTabQuery'
import { DESTINATION_TABS } from '@/components/destinations/tabs/tabs'
import DestinationOverviewTab from '@/components/destinations/tabs/DestinationOverviewTab.vue'
import ScopedSnapshotList from '@/components/snapshots/ScopedSnapshotList.vue'
import DestinationRetentionTab from '@/components/destinations/tabs/DestinationRetentionTab.vue'
import DestinationIntegrityTab from '@/components/destinations/tabs/DestinationIntegrityTab.vue'
import DestinationSettingsTab from '@/components/destinations/tabs/DestinationSettingsTab.vue'
import RecentJobsCard from '@/components/shared/RecentJobsCard.vue'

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
const loading = ref(true)
const error = ref<string | null>(null)

// ---------------------------------------------------------------------------
// State — jobs (retention runs + backups touching this destination)
// ---------------------------------------------------------------------------

interface JobListResponse { items: Job[]; total: number }

const jobs = ref<Job[]>([])
const jobsLoading = ref(true)

// ---------------------------------------------------------------------------
// State: snapshot summary (the newest one and the count, for the Overview
// tab and the Snapshots tab's count)
// ---------------------------------------------------------------------------

const latestSnapshot = ref<Snapshot | null>(null)
const snapshotTotal = ref<number | null>(null)
const snapshotsLoading = ref(true)

// ---------------------------------------------------------------------------
// Tabs: the open tab lives in the URL (?tab=retention)
// ---------------------------------------------------------------------------

const tab = useTabQuery(DESTINATION_TABS, 'overview')

// ---------------------------------------------------------------------------
// Edit / Delete / Trigger
// ---------------------------------------------------------------------------

const editSheetOpen = ref(false)
const deleteDialogOpen = ref(false)
const deleteLoading = ref(false)
const triggerLoading = ref(false)
const checkLoading = ref(false)
const syncLoading = ref(false)
const syncMessage = ref<string | null>(null)
const resetRepoDialogOpen = ref(false)
const resetRepoLoading = ref(false)
const acknowledgeLoading = ref(false)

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

async function fetchSnapshotSummary({ quiet = false }: FetchOptions = {}) {
    if (!quiet) snapshotsLoading.value = true
    try {
        const res = await api<ApiResponse<{ items: Snapshot[]; total: number }>>(
            `/api/v1/snapshots?destination_id=${destinationId}&limit=1&offset=0`
        )
        latestSnapshot.value = res.data.items[0] ?? null
        snapshotTotal.value = res.data.total
    } catch {
        // Non-fatal: the summary shows no count
    } finally {
        if (!quiet) snapshotsLoading.value = false
    }
}

// refreshAll reloads the destination, its latest jobs and its snapshot count.
function refreshAll(options: FetchOptions = {}) {
    return Promise.all([fetchDestination(options), fetchJobs(options), fetchSnapshotSummary(options)])
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

async function triggerRetention() {
    triggerLoading.value = true
    error.value = null
    try {
        await api(`/api/v1/destinations/${destinationId}/trigger-retention`, { method: 'POST' })
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.triggerRetentionFailed'))
    } finally {
        triggerLoading.value = false
    }
}

// triggerCheck runs the destination's integrity check now (issue #307). Works
// even when scheduled checks are off: it only needs the maintenance agent.
async function triggerCheck() {
    checkLoading.value = true
    error.value = null
    try {
        await api(`/api/v1/destinations/${destinationId}/trigger-check`, { method: 'POST' })
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.triggerCheckFailed'))
    } finally {
        checkLoading.value = false
    }
}

// syncSnapshots re-reads the repository so snapshots pruned or added outside
// Arkeep are reflected in the snapshot list (issue #288).
async function syncSnapshots() {
    syncLoading.value = true
    error.value = null
    syncMessage.value = null
    try {
        const res = await api<ApiResponse<SyncDestinationResponse>>(
            `/api/v1/destinations/${destinationId}/sync`, { method: 'POST' })
        syncMessage.value = summariseSync([res.data])
        setTimeout(() => { syncMessage.value = null }, 6000)
        fetchDestination()
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.syncFailed'))
    } finally {
        syncLoading.value = false
    }
}

// confirmResetRepository forgets that the repository existed, so the next
// backup creates a new one: for storage replaced on purpose. Until then a
// missing repository fails backups instead of being recreated empty.
async function confirmResetRepository() {
    resetRepoLoading.value = true
    error.value = null
    try {
        const res = await api<ApiResponse<Destination>>(
            `/api/v1/destinations/${destinationId}/reset-repository`, { method: 'POST' })
        destination.value = res.data
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.resetFailed'))
    } finally {
        resetRepoLoading.value = false
        resetRepoDialogOpen.value = false
    }
}

// onPruneTriggered shows the prune job that "Run prune now" just started.
function onPruneTriggered() {
    error.value = null
    setTimeout(fetchJobs, 800)
}

// acknowledgeExternalRemoval clears the alert on snapshots removed outside
// Arkeep, which releases the retention sweeps held meanwhile.
async function acknowledgeExternalRemoval() {
    acknowledgeLoading.value = true
    error.value = null
    try {
        const res = await api<ApiResponse<Destination>>(
            `/api/v1/destinations/${destinationId}/external-removal/acknowledge`, { method: 'POST' })
        destination.value = res.data
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.acknowledgeFailed'))
    } finally {
        acknowledgeLoading.value = false
    }
}

async function confirmDelete() {
    deleteLoading.value = true
    try {
        await api(`/api/v1/destinations/${destinationId}`, { method: 'DELETE' })
        router.push('/destinations')
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('destinationDetail.deleteFailed'))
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

const tabs = computed<PageTab[]>(() => {
    const d = destination.value
    return [
        { value: 'overview', label: t('destinationTabs.tabs.overview'), icon: LayoutDashboard },
        {
            value: 'snapshots', label: t('destinationTabs.tabs.snapshots'), icon: Archive, count: snapshotTotal.value,
            status: d?.external_removal_at ? 'failing' : null,
            statusLabel: t('destinationDetail.externalRemovalBadge'),
        },
        {
            value: 'retention', label: t('destinationTabs.tabs.retention'), icon: CalendarClock,
            status: d?.retention_needs_review ? 'warning' : null,
            statusLabel: t('destinations.retentionNeedsReview'),
        },
        {
            value: 'integrity', label: t('destinationTabs.tabs.integrity'), icon: ShieldCheck,
            status: d?.last_check_status === 'failed' ? 'failing'
                : d?.check_enabled && !d.retention_agent_id ? 'warning' : null,
            statusLabel: d?.last_check_status === 'failed' ? t('destinationTabs.health.checkFailed') : t('destinationTabs.health.noMaintenanceAgent'),
        },
        {
            value: 'settings', label: t('destinationTabs.tabs.settings'), icon: Settings2,
            status: d?.maintenance ? 'warning' : null,
            statusLabel: t('destinationDetail.inMaintenance'),
        },
        { value: 'activity', label: t('destinationTabs.tabs.activity'), icon: ListChecks },
    ]
})

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(() => Promise.all([fetchDestination(), fetchJobs(), fetchSnapshotSummary()]))

// Keep the snapshot count current as backups, syncs and retention change it.
useLiveRefresh('snapshots', fetchSnapshotSummary)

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
        <div class="flex items-start justify-between gap-4">
            <div class="flex items-center gap-3">
                <Button variant="ghost" size="icon" :aria-label="t('destinationDetail.backToDestinations')" @click="router.push('/destinations')">
                    <ArrowLeft class="w-4 h-4" />
                </Button>
                <div>
                    <div v-if="loading" class="flex flex-col gap-1.5">
                        <Skeleton class="w-48 h-6" />
                        <Skeleton class="w-32 h-4" />
                    </div>
                    <template v-else-if="destination">
                        <div class="flex items-center gap-2.5 flex-wrap">
                            <h1 class="text-2xl font-semibold tracking-tight">{{ destination.name }}</h1>
                            <StatusBadge v-if="!destination.enabled" status="idle" :label="t('common.disabled')" />
                            <Badge v-if="destination.append_only" variant="outline">{{ t('destinations.appendOnly') }}</Badge>
                            <StatusBadge v-if="destination.maintenance" status="warning"
                                :label="t('destinationDetail.inMaintenance')" />
                            <Badge v-if="destination.locks.length" variant="outline">{{ lockLabel(destination.locks) }}</Badge>
                            <StatusBadge v-if="destination.retention_needs_review" status="warning"
                                :label="t('destinations.retentionNeedsReview')" />
                            <StatusBadge v-if="destination.external_removal_at" status="failing"
                                :label="t('destinationDetail.externalRemovalBadge')" />
                        </div>
                        <p class="mt-0.5 text-sm text-muted-foreground">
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
                        </p>
                    </template>
                </div>
            </div>

            <!-- Actions -->
            <div v-if="!loading && destination" class="flex items-center gap-2">
                <RefreshButton live :loading="loading" :refresh="refreshAll" />
                <Button v-if="authStore.isAdmin && destination.retention_enabled && !destination.append_only"
                    variant="outline" size="sm" :disabled="triggerLoading" @click="triggerRetention">
                    <Loader2 v-if="triggerLoading" class="w-4 h-4 mr-1.5 animate-spin" />
                    <Play v-else class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.runRetentionNow') }}
                </Button>
                <Button v-if="authStore.isAdmin && destination.retention_agent_id"
                    variant="outline" size="sm" :disabled="checkLoading" @click="triggerCheck">
                    <Loader2 v-if="checkLoading" class="w-4 h-4 mr-1.5 animate-spin" />
                    <ShieldCheck v-else class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.runCheckNow') }}
                </Button>
                <Button v-if="authStore.isAdmin" variant="outline" size="sm" :disabled="syncLoading"
                    @click="syncSnapshots">
                    <Loader2 v-if="syncLoading" class="w-4 h-4 mr-1.5 animate-spin" />
                    <RefreshCcw v-else class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.syncSnapshots') }}
                </Button>
                <Button v-if="authStore.isAdmin && destination.repo_initialized_at" variant="outline" size="sm"
                    data-testid="reset-repository" @click="resetRepoDialogOpen = true">
                    <DatabaseBackup class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.newRepository') }}
                </Button>
                <Button v-if="authStore.isAdmin" variant="outline" size="sm" @click="editSheetOpen = true">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('common.edit') }}
                </Button>
                <Button v-if="authStore.isAdmin" variant="outline" size="sm"
                    class="text-destructive hover:text-destructive border-destructive/30 hover:bg-destructive/5"
                    @click="deleteDialogOpen = true">
                    <Trash2 class="w-4 h-4 mr-1.5" />
                    {{ t('common.delete') }}
                </Button>
            </div>
        </div>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>
        <Alert v-if="syncMessage" variant="success">
            <AlertDescription>{{ syncMessage }}</AlertDescription>
        </Alert>

        <!-- Snapshots removed outside Arkeep: retention is held until acknowledged,
             so the alert stays above every tab. -->
        <Alert v-if="destination?.external_removal_at" variant="destructive" data-testid="external-removal-alert">
            <ShieldAlert aria-hidden="true" />
            <AlertTitle>{{ t('destinationDetail.externalRemovalTitle') }}</AlertTitle>
            <AlertDescription class="flex flex-col items-start gap-3">
                <p>{{ t('destinationDetail.externalRemovalBody', { at: formatDateTime(destination.external_removal_at) }) }}</p>
                <!-- Only retention sweeps are held: say so where they run. -->
                <p v-if="destination.retention_enabled && !destination.append_only" data-testid="external-removal-held">
                    {{ t('destinationDetail.externalRemovalHeld') }}
                </p>
                <Button v-if="authStore.isAdmin" variant="outline" size="sm"
                    data-testid="acknowledge-external-removal" :disabled="acknowledgeLoading"
                    @click="acknowledgeExternalRemoval">
                    <Loader2 v-if="acknowledgeLoading" class="w-4 h-4 mr-1.5 motion-safe:animate-spin" />
                    {{ t('destinationDetail.acknowledge') }}
                </Button>
            </AlertDescription>
        </Alert>

        <!-- ── Tabs (Overview, Snapshots, Retention, Integrity, Settings, Activity) ── -->
        <div v-if="loading" class="flex flex-col gap-4">
            <Skeleton class="h-10 w-full max-w-xl" />
            <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Skeleton v-for="n in 4" :key="n" class="h-24 rounded-lg" />
            </div>
        </div>
        <Tabs v-else-if="destination" v-model="tab" class="gap-6">
            <PageTabsList :tabs="tabs" :label="t('destinationTabs.label')" :active="tab" />

            <TabsContent value="overview">
                <DestinationOverviewTab :destination="destination" :jobs="jobs" :jobs-loading="jobsLoading"
                    :latest-snapshot="latestSnapshot" :snapshot-total="snapshotTotal"
                    :snapshots-loading="snapshotsLoading" @navigate="tab = $event" />
            </TabsContent>
            <TabsContent value="snapshots">
                <ScopedSnapshotList scope="destination" :id="destinationId" />
            </TabsContent>
            <TabsContent value="retention">
                <DestinationRetentionTab :destination="destination" :running="triggerLoading"
                    @edit="editSheetOpen = true" @run="triggerRetention" @prune-triggered="onPruneTriggered"
                    @error="error = $event" @changed="onRepairChanged" />
            </TabsContent>
            <TabsContent value="integrity">
                <DestinationIntegrityTab :destination="destination" :running="checkLoading"
                    @edit="editSheetOpen = true" @run="triggerCheck" />
            </TabsContent>
            <TabsContent value="settings">
                <DestinationSettingsTab :destination="destination" :type-label="typeLabel(destination.type)"
                    @edit="editSheetOpen = true" @reset-repository="resetRepoDialogOpen = true"
                    @delete="deleteDialogOpen = true" @changed="onRepairChanged" @probed="refreshDestination" />
            </TabsContent>
            <TabsContent value="activity">
                <RecentJobsCard :jobs="jobs" :loading="jobsLoading" :all-query="{ destination_id: destinationId }"
                    :empty-detail="t('destinationDetail.noJobsDetail')" @refresh="fetchJobs()" />
            </TabsContent>
        </Tabs>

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
