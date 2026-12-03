<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { VisXYContainer, VisArea, VisAxis } from '@unovis/vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription } from '@/components/ui/alert'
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
import {
    ArrowLeft,
    PencilLine,
    Trash2,
    KeyRound,
    WifiOff,
    Cpu,
    MemoryStick,
    HardDrive,
    LayoutDashboard,
    Activity,
    ListChecks,
    ArrowRight,
} from '@lucide/vue'
import { Tabs, TabsContent } from '@/components/ui/tabs'
import PageTabsList from '@/components/shared/PageTabsList.vue'
import SectionCard from '@/components/shared/SectionCard.vue'
import JobRunList from '@/components/shared/JobRunList.vue'
import RecentJobsCard from '@/components/shared/RecentJobsCard.vue'
import AgentPoliciesCard from '@/components/agents/AgentPoliciesCard.vue'
import { useTabQuery } from '@/composables/useTabQuery'
import type { PageTab } from '@/lib/pageTabs'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { agentBadge } from '@/lib/status'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { api, apiErrorMessage } from '@/services/api'
import { useI18n } from 'vue-i18n'
import { wsClient } from '@/services/websocket'
import type { Agent, AgentStatus, Job, ApiResponse } from '@/types'
import AgentSheet from '@/components/agents/AgentSheet.vue'
import AgentDeleteDialog from '@/components/agents/AgentDeleteDialog.vue'
import AgentToolsIndicator from '@/components/agents/AgentToolsIndicator.vue'
import {
    ChartContainer,
    ChartCrosshair,
    ChartTooltip,
    ChartTooltipContent,
    componentToString,
    type ChartConfig,
} from '@/components/ui/chart'
import { EMPTY_VALUE, formatRelative } from '@/lib/format'
import { useNow } from '@/composables/useNow'
import TimeAgo from '@/components/shared/TimeAgo.vue'

defineOptions({ inheritAttrs: false })

// ---------------------------------------------------------------------------
// Route / Router
// ---------------------------------------------------------------------------

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t } = useI18n()
const now = useNow()
const agentId = route.params.id as string

// ---------------------------------------------------------------------------
// State — agent
// ---------------------------------------------------------------------------

const agent = ref<Agent | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)
const liveStatus = ref<AgentStatus | null>(null)

const mergedAgent = computed(() => {
    if (!agent.value) return null
    return {
        ...agent.value,
        status: liveStatus.value ?? agent.value.status,
    }
})

// ---------------------------------------------------------------------------
// State — jobs
// ---------------------------------------------------------------------------

interface JobListResponse { items: Job[]; total: number }

const jobs = ref<Job[]>([])
const jobsLoading = ref(true)

// The open tab lives in the URL (?tab=system).
const AGENT_TABS = ['overview', 'system', 'activity'] as const
const tab = useTabQuery(AGENT_TABS, 'overview')

const tabs = computed<PageTab[]>(() => [
    { value: 'overview', label: t('agentTabs.tabs.overview'), icon: LayoutDashboard },
    { value: 'system', label: t('agentTabs.tabs.system'), icon: Activity },
    { value: 'activity', label: t('agentTabs.tabs.activity'), icon: ListChecks },
])

// ---------------------------------------------------------------------------
// State — metrics history (rolling 10 points, one per heartbeat)
// ---------------------------------------------------------------------------

// Maximum number of data points to keep in the chart history.
const MAX_POINTS = 10

interface MetricPoint { cpu: number; mem: number; disk: number }

const metricsHistory = ref<MetricPoint[]>([])
const hasMetrics = computed(() => metricsHistory.value.length > 0)

// Reversed so newest is at index 0 (left). Label embedded so the tooltip
// cache key (which is based on the data object) naturally includes it.
const chartData = computed(() =>
    [...metricsHistory.value].reverse().map((p, i) => ({
        ...p,
        _label: t('agentDetail.secondsAgo', { n: i * 30 }),
    }))
)

const chartTickValues = computed(() =>
    chartData.value.map((_, i) => i)
)

const crosshairSeriesColors = [
    'var(--color-cpu)',
    'var(--color-mem)',
    'var(--color-disk)',
]

const crosshairColor = (_d: unknown, i: number) =>
    crosshairSeriesColors[i] ?? 'var(--foreground)'

// ---------------------------------------------------------------------------
// Edit / Delete sheet
// ---------------------------------------------------------------------------

const editSheetOpen = ref(false)
const deleteDialogOpen = ref(false)
const resetIdentityDialogOpen = ref(false)
const resetIdentityLoading = ref(false)

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

async function fetchAgent({ quiet = false }: FetchOptions = {}) {
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const res = await api<ApiResponse<Agent>>(`/api/v1/agents/${agentId}`)
        agent.value = res.data
        error.value = null
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('agentDetail.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

async function fetchJobs({ quiet = false }: FetchOptions = {}) {
    if (!quiet) jobsLoading.value = true
    try {
        const res = await api<ApiResponse<JobListResponse>>(
            `/api/v1/jobs?agent_id=${agentId}&limit=10&offset=0`
        )
        jobs.value = res.data.items
    } catch {
        // Non-fatal — jobs section just stays empty
    } finally {
        if (!quiet) jobsLoading.value = false
    }
}

// refreshAll reloads the agent and its latest jobs.
function refreshAll(options: FetchOptions = {}) {
    return Promise.all([fetchAgent(options), fetchJobs(options)])
}

// ---------------------------------------------------------------------------
// WebSocket subscription
// ---------------------------------------------------------------------------

let unsubscribe: (() => void) | null = null

function subscribe() {
    unsubscribe = wsClient.subscribe(`agent:${agentId}`, (msg: any) => {
        if (msg?.type === 'agent.status' && msg?.payload?.status) {
            liveStatus.value = msg.payload.status as AgentStatus
        }
        if (msg?.type === 'agent.metrics' && msg?.payload) {
            const p = msg.payload
            metricsHistory.value.push({
                cpu: Math.round(p.cpu_percent ?? 0),
                mem: Math.round(p.mem_percent ?? 0),
                disk: Math.round(p.disk_percent ?? 0),
            })
            // Keep only the last MAX_POINTS entries
            if (metricsHistory.value.length > MAX_POINTS) {
                metricsHistory.value.shift()
            }
        }
    })
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------


// ---------------------------------------------------------------------------
// Reset identity
// ---------------------------------------------------------------------------

async function confirmResetIdentity() {
    resetIdentityLoading.value = true
    try {
        await api(`/api/v1/agents/${agentId}/reset-identity`, { method: 'POST' })
        await fetchAgent()
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('agentDetail.resetFailed'))
    } finally {
        resetIdentityLoading.value = false
        resetIdentityDialogOpen.value = false
    }
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------





// ---------------------------------------------------------------------------
// Chart configuration — colours from the design-system palette
// ---------------------------------------------------------------------------

// Labels are getters so the legend and tooltips follow a language change.
const metricsChartConfig = {
    cpu: { get label() { return t('agentDetail.cpu') }, color: 'var(--chart-2)' }, // teal
    mem: { get label() { return t('agentDetail.memory') }, color: 'var(--chart-3)' }, // warm yellow
    disk: { get label() { return t('agentDetail.disk') }, color: 'var(--chart-4)' }, // violet
} satisfies ChartConfig

// componentToString must be called during setup (it calls useId internally).
const metricsTooltip = componentToString(metricsChartConfig, ChartTooltipContent, {
    config: metricsChartConfig,
    labelKey: '_label',
    valueFormatter: (v: number) => `${v}%`,
} as any)

// ---------------------------------------------------------------------------
// Latest metric values for the legend
// ---------------------------------------------------------------------------

const latestMetrics = computed(() => {
    if (!hasMetrics.value) return null
    return metricsHistory.value[metricsHistory.value.length - 1]
})

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(async () => {
    await Promise.all([fetchAgent(), fetchJobs()])
    subscribe()
})

onUnmounted(() => {
    unsubscribe?.()
})

// Refresh the recent jobs in place when a job is created or changes on the
// server.
useLiveRefresh('jobs', fetchJobs)

// Refresh the agent in place when it changes on the server (a rename, its
// identity, its status).
useLiveRefresh((c) => c.type === 'agents' && (c.id === agentId || c.id === ''), fetchAgent)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Back + Header -->
        <div class="flex items-start justify-between gap-4">
            <div class="flex items-center gap-3">
                <Button variant="ghost" size="icon" :aria-label="t('agentDetail.backToAgents')" @click="router.push('/agents')">
                    <ArrowLeft class="w-4 h-4" />
                </Button>
                <div>
                    <div v-if="loading" class="flex flex-col gap-1.5">
                        <Skeleton class="w-48 h-6" />
                        <Skeleton class="w-32 h-4" />
                    </div>
                    <template v-else-if="mergedAgent">
                        <div class="flex items-center gap-2.5">
                            <h1 class="text-2xl font-semibold tracking-tight">{{ mergedAgent.name }}</h1>
                            <StatusBadge v-bind="agentBadge(mergedAgent.status)" />
                        </div>
                        <p class="mt-0.5 text-sm font-mono text-muted-foreground">
                            {{ mergedAgent.hostname || '—' }}
                        </p>
                    </template>
                </div>
            </div>

            <!-- Actions -->
            <div v-if="!loading && mergedAgent" class="flex items-center gap-2">
                <RefreshButton live :loading="loading" :refresh="refreshAll" />
                <Button v-if="authStore.isAdmin" variant="outline" size="sm" @click="editSheetOpen = true">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('agentDetail.rename') }}
                </Button>
                <Button v-if="authStore.isAdmin && mergedAgent.identity_bound" variant="outline" size="sm"
                    @click="resetIdentityDialogOpen = true">
                    <KeyRound class="w-4 h-4 mr-1.5" />
                    {{ t('agentDetail.resetIdentity') }}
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

        <!-- Offline banner -->
        <Alert v-if="!loading && mergedAgent?.status === 'offline'" variant="warning">
            <WifiOff class="h-4 w-4" />
            <AlertDescription>
                {{ t('agentDetail.offline', { time: formatRelative(mergedAgent.last_seen_at, now) }) }}
            </AlertDescription>
        </Alert>

        <!-- Tabs (Overview, System, Activity) -->
        <div v-if="loading" class="flex flex-col gap-4">
            <Skeleton class="h-10 w-full max-w-sm" />
            <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <Skeleton v-for="n in 4" :key="n" class="h-20 rounded-lg" />
            </div>
        </div>
        <Tabs v-else-if="mergedAgent" v-model="tab" class="gap-6">
            <PageTabsList :tabs="tabs" :label="t('agentTabs.label')" :active="tab" />

            <TabsContent value="overview" class="flex flex-col gap-6">
                <SectionCard>
                    <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                        <div class="rounded-lg bg-muted/50 p-4">
                            <dt class="text-xs text-muted-foreground">{{ t('agentDetail.osArch') }}</dt>
                            <dd class="mt-1 text-base font-semibold">
                                {{ [mergedAgent.os, mergedAgent.arch].filter(Boolean).join(' / ') || EMPTY_VALUE }}
                            </dd>
                        </div>
                        <div class="min-w-0 rounded-lg bg-muted/50 p-4" data-testid="agent-version">
                            <dt class="text-xs text-muted-foreground">{{ t('agentDetail.version') }}</dt>
                            <!-- A long version (with build metadata) wraps inside the card on a phone. -->
                            <dd class="mt-1 flex min-w-0 flex-wrap items-center gap-1.5">
                                <span class="min-w-0 break-all font-mono text-base font-semibold">{{ mergedAgent.version || EMPTY_VALUE }}</span>
                                <AgentToolsIndicator :restic-version="mergedAgent.restic_version"
                                    :rclone-version="mergedAgent.rclone_version" />
                            </dd>
                        </div>
                        <div class="rounded-lg bg-muted/50 p-4">
                            <dt class="text-xs text-muted-foreground">{{ t('agentDetail.lastSeen') }}</dt>
                            <dd class="mt-1 text-base font-semibold"><TimeAgo :value="mergedAgent.last_seen_at" /></dd>
                        </div>
                        <div class="rounded-lg bg-muted/50 p-4">
                            <dt class="text-xs text-muted-foreground">{{ t('agentDetail.registered') }}</dt>
                            <dd class="mt-1 text-base font-semibold"><TimeAgo :value="mergedAgent.created_at" mode="absolute" /></dd>
                        </div>
                    </dl>
                </SectionCard>

                <AgentPoliciesCard :agent-id="agentId" />

                <SectionCard :title="t('agentDetail.recentJobs')">
                    <template #actions>
                        <Button variant="ghost" size="sm" class="-mr-2" @click="tab = 'activity'">
                            {{ t('destinationTabs.overview.allActivity') }}
                            <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                        </Button>
                    </template>
                    <JobRunList :jobs="jobs.slice(0, 5)" :loading="jobsLoading" :empty="t('agentDetail.noJobsDetail')" />
                </SectionCard>
            </TabsContent>

            <TabsContent value="system">
            <!-- Metrics chart -->
            <SectionCard :title="t('agentDetail.resourceUsage')" :description="t('agentDetail.heartbeatNote', { n: MAX_POINTS })">
                <template #actions>
                    <!-- Legend -->
                    <div class="flex flex-wrap items-center gap-4 text-xs text-muted-foreground">
                        <div class="flex items-center gap-1.5">
                            <Cpu class="w-3.5 h-3.5" :style="{ color: 'var(--chart-2)' }" />
                            <span>{{ t('agentDetail.cpu') }}</span>
                            <span v-if="latestMetrics" class="font-mono font-medium text-foreground">
                                {{ latestMetrics.cpu }}%
                            </span>
                            <span v-else>—</span>
                        </div>
                        <div class="flex items-center gap-1.5">
                            <MemoryStick class="w-3.5 h-3.5" :style="{ color: 'var(--chart-3)' }" />
                            <span>{{ t('agentDetail.memory') }}</span>
                            <span v-if="latestMetrics" class="font-mono font-medium text-foreground">
                                {{ latestMetrics.mem }}%
                            </span>
                            <span v-else>—</span>
                        </div>
                        <div class="flex items-center gap-1.5">
                            <HardDrive class="w-3.5 h-3.5" :style="{ color: 'var(--chart-4)' }" />
                            <span>{{ t('agentDetail.disk') }}</span>
                            <span v-if="latestMetrics" class="font-mono font-medium text-foreground">
                                {{ latestMetrics.disk }}%
                            </span>
                            <span v-else>—</span>
                        </div>
                    </div>
                </template>

                <!-- Chart or placeholder -->
                <div class="h-48 relative">
                    <template v-if="hasMetrics">
                        <ChartContainer :config="metricsChartConfig" :cursor="true">
                            <VisXYContainer :data="chartData" :y-domain="[0, 100]">
                                <VisArea :x="(_d: any, i: number) => i" :y="(d: any) => d.cpu"
                                    :color="() => 'var(--color-cpu)'" :opacity="0.15" :line="true" />
                                <VisArea :x="(_d: any, i: number) => i" :y="(d: any) => d.mem"
                                    :color="() => 'var(--color-mem)'" :opacity="0.15" :line="true" />
                                <VisArea :x="(_d: any, i: number) => i" :y="(d: any) => d.disk"
                                    :color="() => 'var(--color-disk)'" :opacity="0.15" :line="true" />

                                <VisAxis type="x" :tickValues="chartTickValues"
                                    :tick-format="(v: number) => chartData[Math.round(v)]?._label ?? ''" />
                                <VisAxis type="y" :tickValues="[0, 20, 40, 60, 80, 100]"
                                    :tick-format="(v: number) => `${v}%`" />
                                <ChartTooltip />
                                <ChartCrosshair :template="metricsTooltip" :color="crosshairColor" />
                            </VisXYContainer>
                        </ChartContainer>
                    </template>
                    <div v-else class="absolute inset-0 flex items-center justify-center text-sm text-muted-foreground">
                        {{ t('agentDetail.waitingHeartbeat') }}
                    </div>
                </div>
            </SectionCard>
            </TabsContent>

            <TabsContent value="activity">
                <RecentJobsCard :jobs="jobs" :loading="jobsLoading" :all-query="{ agent_id: agentId }"
                    :empty-detail="t('agentDetail.noJobsDetail')" @refresh="fetchJobs()" />
            </TabsContent>
        </Tabs>

    </div>

    <!-- Edit sheet -->
    <AgentSheet v-if="mergedAgent && editSheetOpen" :agent="mergedAgent" :open="editSheetOpen"
        @update:open="editSheetOpen = $event" @saved="fetchAgent" />

    <!-- Delete dialog -->
    <AgentDeleteDialog :open="deleteDialogOpen" :agent="mergedAgent" @update:open="deleteDialogOpen = $event"
        @deleted="router.push('/agents')" />

    <!-- Reset identity dialog -->
    <AlertDialog :open="resetIdentityDialogOpen" @update:open="resetIdentityDialogOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('agentDetail.resetTitle') }}</AlertDialogTitle>
                <AlertDialogDescription>
                    <span v-if="mergedAgent">
                        <strong>{{ mergedAgent.name }}</strong>{{ t('agentDetail.resetBodySuffix') }}
                    </span>
                </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel :disabled="resetIdentityLoading">{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction :disabled="resetIdentityLoading" @click="confirmResetIdentity">
                    {{ resetIdentityLoading ? t('agentDetail.resetting') : t('agentDetail.resetIdentity') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>
</template>