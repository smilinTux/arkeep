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
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
    ArrowLeft,
    PencilLine,
    Trash2,
    Play,
    Loader2,
    LayoutDashboard,
    Archive,
    Settings2,
    ListChecks,
} from '@lucide/vue'
import { Tabs, TabsContent } from '@/components/ui/tabs'
import PageTabsList from '@/components/shared/PageTabsList.vue'
import RecentJobsCard from '@/components/shared/RecentJobsCard.vue'
import ScopedSnapshotList from '@/components/snapshots/ScopedSnapshotList.vue'
import PolicyOverviewTab from '@/components/policies/tabs/PolicyOverviewTab.vue'
import PolicySettingsTab from '@/components/policies/tabs/PolicySettingsTab.vue'
import { POLICY_TABS } from '@/components/policies/tabs/tabs'
import { useTabQuery } from '@/composables/useTabQuery'
import type { PageTab } from '@/lib/pageTabs'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import type { Policy, Job, ApiResponse, Snapshot } from '@/types'
import PolicySheet from '@/components/policies/PolicySheet.vue'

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
    error.value = null
    try {
        await api(`/api/v1/policies/${policyId}/trigger`, { method: 'POST' })
        // Refresh jobs after a short delay to pick up the new pending job
        setTimeout(fetchJobs, 800)
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('policyDetail.triggerFailed'))
    } finally {
        triggerLoading.value = false
    }
}

async function confirmDelete() {
    deleteLoading.value = true
    try {
        await api(`/api/v1/policies/${policyId}`, { method: 'DELETE' })
        router.push('/policies')
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('policyDetail.deleteFailed'))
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

const tabs = computed<PageTab[]>(() => [
    { value: 'overview', label: t('policyTabs.tabs.overview'), icon: LayoutDashboard },
    { value: 'snapshots', label: t('policyTabs.tabs.snapshots'), icon: Archive, count: snapshotTotal.value },
    { value: 'settings', label: t('policyTabs.tabs.settings'), icon: Settings2 },
    {
        value: 'activity', label: t('policyTabs.tabs.activity'), icon: ListChecks,
        status: jobs.value[0]?.status === 'failed' ? 'failing' : jobs.value[0]?.status === 'running' ? 'running' : null,
        statusLabel: jobs.value[0]?.status === 'failed' ? t('policyTabs.health.failed') : t('policyTabs.health.running'),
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
        <div class="flex items-start justify-between gap-4">
            <div class="flex items-center gap-3">
                <Button variant="ghost" size="icon" :aria-label="t('policyDetail.backToPolicies')" @click="router.push('/policies')">
                    <ArrowLeft class="w-4 h-4" />
                </Button>
                <div>
                    <div v-if="loading" class="flex flex-col gap-1.5">
                        <Skeleton class="w-48 h-6" />
                        <Skeleton class="w-32 h-4" />
                    </div>
                    <template v-else-if="policy">
                        <div class="flex items-center gap-2.5">
                            <h1 class="text-2xl font-semibold tracking-tight">{{ policy.name }}</h1>
                            <StatusBadge v-if="!policy.enabled" status="idle" :label="t('common.disabled')" />
                        </div>
                        <p class="mt-0.5 text-sm text-muted-foreground">
                            <i18n-t keypath="policyDetail.agent" scope="global">
                                <template #name><span class="font-medium text-foreground">{{ policy.agent_name || '—' }}</span></template>
                            </i18n-t>
                        </p>
                    </template>
                </div>
            </div>

            <!-- Actions -->
            <div v-if="!loading && policy" class="flex items-center gap-2">
                <RefreshButton live :loading="loading" :refresh="refreshAll" />
                <!-- The span receives hover while the disabled button has pointer-events: none -->
                <Tooltip v-if="authStore.isAdmin" :disabled="policy.enabled">
                    <TooltipTrigger as-child>
                        <span :tabindex="policy.enabled ? undefined : 0">
                            <Button variant="outline" size="sm" :disabled="!policy.enabled || triggerLoading"
                                @click="triggerPolicy">
                                <Loader2 v-if="triggerLoading" class="w-4 h-4 mr-1.5 animate-spin" />
                                <Play v-else class="w-4 h-4 mr-1.5" />
                                {{ t('policies.runNow') }}
                            </Button>
                        </span>
                    </TooltipTrigger>
                    <TooltipContent>{{ t('policies.enableToRun') }}</TooltipContent>
                </Tooltip>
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

        <!-- ── Tabs (Overview, Snapshots, Settings, Activity) ──────────────── -->
        <div v-if="loading" class="flex flex-col gap-4">
            <Skeleton class="h-10 w-full max-w-md" />
            <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Skeleton v-for="n in 4" :key="n" class="h-24 rounded-lg" />
            </div>
        </div>
        <Tabs v-else-if="policy" v-model="tab" class="gap-6">
            <PageTabsList :tabs="tabs" :label="t('policyTabs.label')" :active="tab" />

            <TabsContent value="overview">
                <PolicyOverviewTab :policy="policy" :jobs="jobs" :jobs-loading="jobsLoading"
                    :snapshot-total="snapshotTotal" :snapshots-loading="snapshotsLoading" @navigate="tab = $event" />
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
                <AlertDialogAction class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
                    :disabled="deleteLoading" @click="confirmDelete">
                    {{ deleteLoading ? t('policies.deleting') : t('common.delete') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>
</template>