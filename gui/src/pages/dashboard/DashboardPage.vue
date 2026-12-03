<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { VisXYContainer, VisGroupedBar, VisAxis, VisArea } from '@unovis/vue'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Server, ShieldCheck, BriefcaseBusiness, Camera, AlertCircle, CheckCircle, XCircle } from '@lucide/vue'
import { useI18n } from 'vue-i18n'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Job } from '@/types'
import {
    ChartContainer,
    ChartCrosshair,
    ChartTooltip,
    ChartTooltipContent,
    componentToString,
    type ChartConfig,
} from '@/components/ui/chart'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { formatBytes, formatElapsed, formatShortDate } from '@/lib/format'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import { Skeleton } from '@/components/ui/skeleton'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'

// ---------------------------------------------------------------------------
// Local types — mirror dashboardResponse in server/internal/api/dashboard.go
// ---------------------------------------------------------------------------

interface DayJobActivity {
    date: string        // "YYYY-MM-DD"
    succeeded: number
    failed: number
}

interface DaySizeActivity {
    date: string        // "YYYY-MM-DD"
    size_bytes: number
}

interface DashboardData {
    agents_total: number
    agents_online: number
    policies_total: number
    policies_active: number
    jobs_today_total: number
    jobs_today_succeeded: number
    jobs_today_failed: number
    snapshots_total: number
    snapshots_total_size: number  // bytes
    // Integrity checks (issue #307): destinations with checks enabled, and how
    // many of them failed their most recent check.
    checks_enabled: number
    checks_failed: number
    job_activity: DayJobActivity[]   // 7 entries, index 0 = oldest
    size_activity: DaySizeActivity[] // 7 entries, index 0 = oldest
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const { t } = useI18n()
const loading = ref(true)
const error = ref<string | null>(null)
const data = ref<DashboardData | null>(null)
const recentJobs = ref<Job[]>([])

// On a phone: policy and status on top, then type, agent, start and duration.
const recentJobColumns = computed<ListColumn[]>(() => [
    { key: 'policy', label: t('dashboard.policy'), mobile: 'title', class: 'font-medium' },
    { key: 'type', label: t('dashboard.type') },
    { key: 'agent', label: t('dashboard.agent'), class: 'text-muted-foreground' },
    { key: 'status', label: t('dashboard.status'), mobile: 'status' },
    { key: 'started', label: t('dashboard.started'), class: 'text-sm text-muted-foreground' },
    { key: 'duration', label: t('dashboard.duration'), from: 'xl', class: 'text-sm text-muted-foreground font-mono' },
])

// ---------------------------------------------------------------------------
// Chart configuration — colours come from the design-system CSS variables.
// ---------------------------------------------------------------------------

// Labels are getters so the legend and tooltips follow a language change.
const jobsChartConfig = {
    succeeded: { get label() { return t('dashboard.chartSucceeded') }, color: 'var(--chart-2)' },
    failed: { get label() { return t('dashboard.chartFailed') }, color: 'var(--chart-5)' },
} satisfies ChartConfig

const sizeChartConfig = {
    size: { get label() { return t('dashboard.chartBackedUp') }, color: 'var(--chart-1)' }, // brand primary; unit shown in the card title
} satisfies ChartConfig

// ---------------------------------------------------------------------------
// Chart helpers
// ---------------------------------------------------------------------------


const jobsData = computed(() =>
    data.value?.job_activity.map(d => ({
        date: formatShortDate(d.date),
        succeeded: d.succeeded,
        failed: d.failed,
    })) ?? []
)

// Pick a single unit for the whole size chart based on the largest day, so small
// backups (e.g. a few MB) are still visible instead of rounding to 0.00 GB.
const sizeUnit = computed(() => {
    const max = Math.max(0, ...(data.value?.size_activity.map(d => d.size_bytes) ?? [0]))
    const k = 1024
    const units = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = max > 0 ? Math.min(units.length - 1, Math.floor(Math.log(max) / Math.log(k))) : 0
    return { divisor: Math.pow(k, i), label: units[i] }
})

const sizeData = computed(() =>
    data.value?.size_activity.map(d => ({
        date: formatShortDate(d.date),
        size: parseFloat((d.size_bytes / sizeUnit.value.divisor).toFixed(2)),
    })) ?? []
)

// Accessible aria-labels summarising each chart for screen readers.
const jobsChartAriaLabel = computed(() => {
    if (!data.value) return t('dashboard.jobsChartLoading')
    const total = data.value.job_activity.reduce((s, d) => s + d.succeeded + d.failed, 0)
    const failed = data.value.job_activity.reduce((s, d) => s + d.failed, 0)
    return t('dashboard.jobsChartSummary', { total, failed })
})

const sizeChartAriaLabel = computed(() => {
    if (!data.value) return t('dashboard.sizeChartLoading')
    const totalBytes = data.value.size_activity.reduce((s, d) => s + d.size_bytes, 0)
    return t('dashboard.sizeChartSummary', { size: formatBytes(totalBytes) })
})

// componentToString must be called during setup (it calls useId internally).
const jobsTooltip = componentToString(jobsChartConfig, ChartTooltipContent, {
    config: jobsChartConfig,
    labelFormatter: (x: number | Date) => jobsData.value[x as number]?.date ?? '',
})

const sizeTooltip = componentToString(sizeChartConfig, ChartTooltipContent, {
    config: sizeChartConfig,
    labelFormatter: (x: number | Date) => sizeData.value[x as number]?.date ?? '',
})

// ---------------------------------------------------------------------------
// Table helpers — imported from @/lib/jobUtils
// ---------------------------------------------------------------------------



// ---------------------------------------------------------------------------
// Data fetching — dashboard aggregates + last 5 jobs in parallel
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): two live
// refreshes, or a live refresh and the refresh button, may answer out of order.
const beginRequest = requestOrder()

async function fetchAll({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const [dashRes, jobsRes] = await Promise.all([
            api<ApiResponse<DashboardData>>('/api/v1/dashboard'),
            api<ApiResponse<{ items: Job[]; total: number }>>('/api/v1/jobs?limit=5'),
        ])
        if (!request.show()) return
        data.value = dashRes.data
        recentJobs.value = jobsRes.data.items
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('dashboard.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

onMounted(fetchAll)

// Refresh in place when something the dashboard counts changes on the server:
// the recent jobs, and the counters of agents, policies, destinations (checks),
// snapshots and jobs.
useLiveRefresh(['jobs', 'agents', 'policies', 'destinations', 'snapshots'], fetchAll)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('dashboard.title')" :description="t('dashboard.subtitle')">
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="fetchAll" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertCircle class="size-4" />
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Integrity check failures (issue #307) — a damaged repository is
             worth interrupting for, so it is a banner rather than a stat. -->
        <Alert v-if="(data?.checks_failed ?? 0) > 0" variant="destructive">
            <AlertCircle class="size-4" />
            <AlertDescription class="flex flex-wrap items-center gap-x-2">
                {{ t('dashboard.checksFailed', data?.checks_failed ?? 0, {
                    named: {
                        failed: data?.checks_failed,
                        destinations: t('dashboard.checksFailedDestinations', data?.checks_enabled ?? 0),
                    },
                }) }}
                <RouterLink to="/destinations" class="underline underline-offset-4 font-medium">{{ t('dashboard.viewDestinations') }}</RouterLink>
            </AlertDescription>
        </Alert>

        <!-- ── Stat cards ──────────────────────────────────────────────────────── -->
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">

            <!-- Agents -->
            <Card>
                <CardHeader class="flex flex-row items-center justify-between pb-2">
                    <CardTitle class="text-sm font-medium text-muted-foreground">{{ t('dashboard.agents') }}</CardTitle>
                    <Server class="w-4 h-4 text-muted-foreground" />
                </CardHeader>
                <CardContent>
                    <template v-if="loading">
                        <Skeleton class="h-8 w-16 mb-1" />
                        <Skeleton class="h-3 w-24" />
                    </template>
                    <template v-else>
                        <p class="text-3xl font-bold tracking-tight">
                            {{ data?.agents_online }}
                            <span class="text-lg font-normal text-muted-foreground">/ {{ data?.agents_total }}</span>
                        </p>
                        <p class="mt-1 text-xs text-muted-foreground">{{ t('dashboard.online') }}</p>
                    </template>
                </CardContent>
            </Card>

            <!-- Active policies -->
            <Card>
                <CardHeader class="flex flex-row items-center justify-between pb-2">
                    <CardTitle class="text-sm font-medium text-muted-foreground">{{ t('dashboard.activePolicies') }}</CardTitle>
                    <ShieldCheck class="w-4 h-4 text-muted-foreground" />
                </CardHeader>
                <CardContent>
                    <template v-if="loading">
                        <Skeleton class="h-8 w-16 mb-1" />
                        <Skeleton class="h-3 w-24" />
                    </template>
                    <template v-else>
                        <p class="text-3xl font-bold tracking-tight">{{ data?.policies_active }}</p>
                        <p class="mt-1 text-xs text-muted-foreground">{{ t('dashboard.ofTotal', { total: data?.policies_total }) }}</p>
                    </template>
                </CardContent>
            </Card>

            <!-- Jobs today -->
            <Card>
                <CardHeader class="flex flex-row items-center justify-between pb-2">
                    <CardTitle class="text-sm font-medium text-muted-foreground">{{ t('dashboard.jobsToday') }}</CardTitle>
                    <BriefcaseBusiness class="w-4 h-4 text-muted-foreground" />
                </CardHeader>
                <CardContent>
                    <template v-if="loading">
                        <Skeleton class="h-8 w-16 mb-1" />
                        <Skeleton class="h-3 w-32" />
                    </template>
                    <template v-else>
                        <p class="text-3xl font-bold tracking-tight">{{ data?.jobs_today_total }}</p>
                        <p class="mt-1 flex items-center gap-2 text-xs text-muted-foreground flex-wrap">
                            <span class="inline-flex items-center gap-1 text-status-healthy font-medium">
                                <CheckCircle class="w-3 h-3 shrink-0" />
                                {{ t('dashboard.succeeded', { n: data?.jobs_today_succeeded }) }}
                            </span>
                            <span class="inline-flex items-center gap-1 font-medium"
                                :class="(data?.jobs_today_failed ?? 0) > 0 ? 'text-status-failing' : 'text-muted-foreground'">
                                <XCircle class="w-3 h-3 shrink-0" />
                                {{ t('dashboard.failed', { n: data?.jobs_today_failed }) }}
                            </span>
                        </p>
                    </template>
                </CardContent>
            </Card>

            <!-- Snapshots -->
            <Card>
                <CardHeader class="flex flex-row items-center justify-between pb-2">
                    <CardTitle class="text-sm font-medium text-muted-foreground">{{ t('dashboard.snapshots') }}</CardTitle>
                    <Camera class="w-4 h-4 text-muted-foreground" />
                </CardHeader>
                <CardContent>
                    <template v-if="loading">
                        <Skeleton class="h-8 w-16 mb-1" />
                        <Skeleton class="h-3 w-28" />
                    </template>
                    <template v-else>
                        <p class="text-3xl font-bold tracking-tight">{{ data?.snapshots_total }}</p>
                        <p class="mt-1 text-xs text-muted-foreground">
                            {{ t('dashboard.totalSize', { size: formatBytes(data?.snapshots_total_size ?? 0) }) }}
                        </p>
                    </template>
                </CardContent>
            </Card>

        </div>

        <!-- ── Charts ─────────────────────────────────────────────────────────── -->
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">

            <!-- Jobs activity -->
            <Card>
                <CardHeader>
                    <CardTitle class="text-sm font-medium">{{ t('dashboard.jobsLast7Days') }}</CardTitle>
                </CardHeader>
                <CardContent>
                    <Skeleton v-if="loading" class="h-44 w-full" />
                    <div v-else class="h-44" role="img" :aria-label="jobsChartAriaLabel">
                        <ChartContainer :config="jobsChartConfig" :cursor="true">
                            <VisXYContainer :data="jobsData">
                                <VisGroupedBar :x="(_d: any, i: number) => i"
                                    :y="[(d: any) => d.succeeded, (d: any) => d.failed]"
                                    :color="(_d: any, i: number) => i === 0 ? 'var(--color-succeeded)' : 'var(--color-failed)'"
                                    :rounded-corners="4" :barMinHeight="0" />
                                <VisAxis type="x"
                                    :tick-values="jobsData.map((_: any, i: number) => i)"
                                    :tick-format="(v: number) => jobsData[Math.round(v)]?.date ?? ''" />
                                <VisAxis type="y" />
                                <ChartTooltip />
                                <ChartCrosshair :template="jobsTooltip"
                                    :color="(_d: any, i: number) => i === 0 ? 'var(--color-succeeded)' : 'var(--color-failed)'" />
                            </VisXYContainer>
                        </ChartContainer>
                    </div>
                </CardContent>
            </Card>

            <!-- Size backed up -->
            <Card>
                <CardHeader>
                    <CardTitle class="text-sm font-medium">{{ t('dashboard.sizeLast7Days', { unit: sizeUnit.label }) }}</CardTitle>
                </CardHeader>
                <CardContent>
                    <Skeleton v-if="loading" class="h-44 w-full" />
                    <div v-else class="h-44" role="img" :aria-label="sizeChartAriaLabel">
                        <ChartContainer :config="sizeChartConfig" :cursor="true">
                            <VisXYContainer :data="sizeData">
                                <VisArea :x="(_d: any, i: number) => i" :y="(d: any) => d.size"
                                    color="var(--color-size)" :opacity="0.3" :line="true" />
                                <VisAxis type="x"
                                    :tick-values="sizeData.map((_: any, i: number) => i)"
                                    :tick-format="(v: number) => sizeData[Math.round(v)]?.date ?? ''" />
                                <VisAxis type="y" />
                                <ChartTooltip />
                                <ChartCrosshair :template="sizeTooltip" color="var(--color-primary)" />
                            </VisXYContainer>
                        </ChartContainer>
                    </div>
                </CardContent>
            </Card>

        </div>

        <!-- ── Recent jobs ────────────────────────────────────────────────────── -->
        <Card>
            <CardHeader>
                <CardTitle class="text-sm font-medium">{{ t('dashboard.recentJobs') }}</CardTitle>
            </CardHeader>
            <CardContent class="p-0">
                <ResponsiveList :items="recentJobs" :columns="recentJobColumns" :loading="loading" flush
                    :label="t('dashboard.recentJobs')" :to="(job) => `/jobs/${job.id}`"
                    :row-label="(job) => t('dashboard.viewJob', { name: job.policy_name })">
                    <!-- A maintenance job has no policy: its card is titled by its type -->
                    <template #policy="{ item: job, card }">{{ job.policy_name || (card ? jobTypeLabel(job.type) : '') }}</template>
                    <template #type="{ item: job, card }">
                        <Badge v-if="!card || job.policy_name" variant="outline" class="capitalize">{{ jobTypeLabel(job.type) }}</Badge>
                    </template>
                    <template #agent="{ item: job }">{{ job.agent_name }}</template>
                    <template #status="{ item: job }">
                        <StatusBadge v-bind="jobBadge(job.status)" />
                    </template>
                    <template #started="{ item: job }">
                        <TimeAgo :value="job.started_at" />
                    </template>
                    <template #duration="{ item: job }">
                        {{ formatElapsed(job.started_at, job.ended_at) }}
                    </template>
                    <template #empty>
                        <div class="flex flex-col items-center justify-center gap-3 py-7 text-center">
                            <div class="p-4 rounded-full bg-muted">
                                <BriefcaseBusiness class="w-10 h-10 text-muted-foreground" />
                            </div>
                            <div>
                                <p class="font-medium">{{ t('dashboard.noJobs') }}</p>
                                <p class="mt-1 text-sm text-muted-foreground">
                                    {{ t('dashboard.noJobsDetail') }}
                                </p>
                            </div>
                        </div>
                    </template>
                </ResponsiveList>
            </CardContent>
        </Card>

    </div>
</template>
