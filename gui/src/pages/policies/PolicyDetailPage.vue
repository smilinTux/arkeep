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
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import {
    PencilLine,
    Trash2,
    Play,
    LayoutDashboard,
    Archive,
    Settings2,
    ListChecks,
} from '@lucide/vue'
import { buttonVariants } from '@/components/ui/button'
import { Tabs, TabsContent } from '@/components/ui/tabs'
import PageTabsList from '@/components/shared/PageTabsList.vue'
import { EMPTY_VALUE } from '@/lib/format'
import { isPartial } from '@/lib/jobUtils'
import RecentJobsCard from '@/components/shared/RecentJobsCard.vue'
import PolicySpaceSection from '@/components/space/PolicySpaceSection.vue'
import ScopedSnapshotList from '@/components/snapshots/ScopedSnapshotList.vue'
import PolicyOverviewTab from '@/components/policies/tabs/PolicyOverviewTab.vue'
import PolicySettingsTab from '@/components/policies/tabs/PolicySettingsTab.vue'
import { POLICY_TABS } from '@/components/policies/tabs/tabs'
import { useTabQuery } from '@/composables/useTabQuery'
import type { PageTab } from '@/lib/pageTabs'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import BackupCalendar from '@/components/shared/BackupCalendar.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import type { PageAction } from '@/components/shared/pageActions'
import { usePageTitle } from '@/composables/usePageTitle'
import { toast } from '@/composables/useToast'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import type { Policy, Job, ApiResponse, Snapshot, TriggerResponse } from '@/types'
import PolicySheet from '@/components/policies/PolicySheet.vue'
import RestoreTestSection from '@/components/policies/RestoreTestSection.vue'

defineOptions({ inheritAttrs: false })

// ---------------------------------------------------------------------------
// Route / Router
// ---------------------------------------------------------------------------

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t } = useI18n()
const policyId = route.params.id as string

// ---------------------------------------------------------------------------
// State — policy
// ---------------------------------------------------------------------------

const policy = ref<Policy | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)

usePageTitle(() => policy.value?.name)

// Run now is the page's main action; deleting stays in the overflow menu.
const headerActions = computed<PageAction[]>(() => {
    const p = policy.value
    if (!p || loading.value || !authStore.isAdmin) return []
    return [
        { key: 'run-now', label: t('policies.runNow'), icon: Play, kind: 'primary', busy: triggerLoading.value,
            disabled: !p.enabled, disabledReason: t('policies.enableToRun'), onSelect: triggerPolicy },
        { key: 'edit', label: t('common.edit'), icon: PencilLine, onSelect: () => { editSheetOpen.value = true } },
        { key: 'delete', label: t('common.delete'), icon: Trash2, kind: 'destructive', onSelect: () => { deleteDialogOpen.value = true } },
    ]
})

// ---------------------------------------------------------------------------
// State — jobs
// ---------------------------------------------------------------------------

interface JobListResponse { items: Job[]; total: number }

const jobs = ref<Job[]>([])
const jobsLoading = ref(true)

// The number of snapshots this policy made, for the Overview and the tab bar.
const snapshotTotal = ref<number | null>(null)
const snapshotsLoading = ref(true)

// The open tab lives in the URL (?tab=settings).
const tab = useTabQuery(POLICY_TABS, 'overview')

// ---------------------------------------------------------------------------
// Edit / Delete / Trigger
// ---------------------------------------------------------------------------

const editSheetOpen = ref(false)
const deleteDialogOpen = ref(false)
const deleteLoading = ref(false)
const triggerLoading = ref(false)

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

async function fetchPolicy({ quiet = false }: FetchOptions = {}) {
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const res = await api<ApiResponse<Policy>>(`/api/v1/policies/${policyId}`)
        policy.value = res.data
        error.value = null
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('policyDetail.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

async function fetchJobs({ quiet = false }: FetchOptions = {}) {
    if (!quiet) jobsLoading.value = true
    try {
        const res = await api<ApiResponse<JobListResponse>>(
            `/api/v1/policies/${policyId}/jobs?limit=10&offset=0`
        )
        jobs.value = res.data.items
    } catch {
        // Non-fatal — jobs section stays empty
    } finally {
        if (!quiet) jobsLoading.value = false
    }
}

async function fetchSnapshotCount({ quiet = false }: FetchOptions = {}) {
    if (!quiet) snapshotsLoading.value = true
    try {
        const res = await api<ApiResponse<{ items: Snapshot[]; total: number }>>(
            `/api/v1/snapshots?policy_id=${policyId}&limit=1&offset=0`
        )
        snapshotTotal.value = res.data.total
    } catch {
        // Non-fatal: the count stays unknown
    } finally {
        if (!quiet) snapshotsLoading.value = false
    }
}

// refreshAll reloads the policy, its latest jobs and its snapshot count.
function refreshAll(options: FetchOptions = {}) {
    return Promise.all([fetchPolicy(options), fetchJobs(options), fetchSnapshotCount(options)])
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

async function triggerPolicy() {
    triggerLoading.value = true
    try {
        const res = await api<ApiResponse<TriggerResponse>>(`/api/v1/policies/${policyId}/trigger`, { method: 'POST' })
        toast.success(t('toast.backupStarted', { name: policy.value?.name ?? '' }), {
            action: { label: t('toast.viewJob'), to: { name: 'job-detail', params: { id: res.data.job_id } } },
        })
        // Refresh jobs after a short delay to pick up the new pending job
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        toast.error(e, t('policyDetail.triggerFailed'))
    } finally {
        triggerLoading.value = false
    }
}

async function confirmDelete() {
    deleteLoading.value = true
    try {
        await api(`/api/v1/policies/${policyId}`, { method: 'DELETE' })
        toast.success(t('toast.deleted', { name: policy.value?.name ?? '' }))
        router.push('/policies')
    } catch (e: any) {
        toast.error(e, t('policyDetail.deleteFailed'))
    } finally {
        deleteLoading.value = false
        deleteDialogOpen.value = false
    }
}

function onSaved() {
    fetchPolicy()
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// The Activity tab's mark: the latest run failed, partly succeeded or runs.
function activityStatus(last: Job | undefined): Pick<PageTab, 'status' | 'statusLabel'> {
    if (!last) return { status: null }
    if (isPartial(last)) return { status: 'warning', statusLabel: t('policyTabs.health.partial') }
    if (last.status === 'failed') return { status: 'failing', statusLabel: t('policyTabs.health.failed') }
    if (last.status === 'running') return { status: 'running', statusLabel: t('policyTabs.health.running') }
    return { status: null }
}

const tabs = computed<PageTab[]>(() => [
    { value: 'overview', label: t('policyTabs.tabs.overview'), icon: LayoutDashboard },
    { value: 'snapshots', label: t('policyTabs.tabs.snapshots'), icon: Archive, count: snapshotTotal.value },
    { value: 'settings', label: t('policyTabs.tabs.settings'), icon: Settings2 },
    {
        value: 'activity', label: t('policyTabs.tabs.activity'), icon: ListChecks,
        ...activityStatus(jobs.value[0]),
    },
])

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(() => Promise.all([fetchPolicy(), fetchJobs(), fetchSnapshotCount()]))

useLiveRefresh('snapshots', fetchSnapshotCount)

// Refresh the recent jobs in place when a job is created or changes on the
// server.
useLiveRefresh('jobs', fetchJobs)

// Refresh the policy in place when it changes on the server (an edit, its
// last and next run).
useLiveRefresh((c) => c.type === 'policies' && (c.id === policyId || c.id === ''), fetchPolicy)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- ── Header ─────────────────────────────────────────────────────── -->
        <PageHeader :title="policy?.name" :loading="loading" back="/policies"
            :back-label="t('policyDetail.backToPolicies')" :actions="headerActions">
            <template v-if="policy" #status>
                <StatusBadge v-if="!policy.enabled" status="idle" :label="t('common.disabled')" />
            </template>
            <template v-if="policy" #description>
                <i18n-t keypath="policyDetail.agent" scope="global">
                    <template #name><span class="font-medium text-foreground">{{ policy.agent_name || EMPTY_VALUE }}</span></template>
                </i18n-t>
            </template>
            <template v-if="!loading && policy" #extra>
                <RefreshButton live :loading="loading" :refresh="refreshAll" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- ── Tabs (Overview, Snapshots, Settings, Activity) ──────────────── -->
        <div v-if="loading" class="flex flex-col gap-4">
            <Skeleton class="h-10 w-full max-w-md" />
            <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Skeleton v-for="n in 4" :key="n" class="h-24 rounded-lg" />
            </div>
        </div>
        <Tabs v-else-if="policy" v-model="tab" class="gap-6">
            <PageTabsList :tabs="tabs" :label="t('policyTabs.label')" :active="tab" />

            <TabsContent value="overview" class="flex flex-col gap-6">
                <PolicyOverviewTab :policy="policy" :jobs="jobs" :jobs-loading="jobsLoading"
                    :snapshot-total="snapshotTotal" :snapshots-loading="snapshotsLoading" @navigate="tab = $event" />
                <RestoreTestSection :policy="policy" @triggered="fetchJobs({ quiet: true })" />
                <!-- Storage: what this policy stores and how it grows -->
                <PolicySpaceSection :policy-id="policyId" />
                <!-- Backup calendar: a year of backups, a day opens its jobs -->
                <BackupCalendar :policy-id="policyId" live />
            </TabsContent>
            <TabsContent value="snapshots">
                <ScopedSnapshotList scope="policy" :id="policyId" />
            </TabsContent>
            <TabsContent value="settings">
                <PolicySettingsTab :policy="policy" @edit="editSheetOpen = true" />
            </TabsContent>
            <TabsContent value="activity">
                <RecentJobsCard :jobs="jobs" :loading="jobsLoading" :all-query="{ policy_id: policyId }"
                    :show-for="false" :empty-detail="t('policyDetail.noJobsDetail')" @refresh="fetchJobs()" />
            </TabsContent>
        </Tabs>

    </div>

    <!-- Edit sheet -->
    <PolicySheet v-if="policy" :policy="policy" :open="editSheetOpen" @update:open="editSheetOpen = $event"
        @saved="onSaved" />

    <!-- Delete dialog -->
    <AlertDialog :open="deleteDialogOpen" @update:open="deleteDialogOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('policies.deleteTitle') }}</AlertDialogTitle>
                <AlertDialogDescription>
                    <span v-if="policy">
                        {{ t('policies.deleteBody', { name: policy.name }) }}
                    </span>
                </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel :disabled="deleteLoading">{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction :class="buttonVariants({ variant: 'destructive' })"
                    :disabled="deleteLoading" @click="confirmDelete">
                    {{ deleteLoading ? t('policies.deleting') : t('common.delete') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>
</template>