<script setup lang="ts">
import { ref, onMounted, useTemplateRef } from 'vue'
import { useRouter } from 'vue-router'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Server, ShieldCheck, BriefcaseBusiness, Camera, AlertCircle, CheckCircle, XCircle } from '@lucide/vue'
import { useI18n } from 'vue-i18n'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Job } from '@/types'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { formatBytes, formatElapsed } from '@/lib/format'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import ActivityCharts from '@/components/dashboard/ActivityCharts.vue'
import FleetHealth from '@/components/dashboard/FleetHealth.vue'
import BackupCalendar from '@/components/shared/BackupCalendar.vue'

// ---------------------------------------------------------------------------
// Local types — mirror dashboardResponse in server/internal/api/dashboard.go
// ---------------------------------------------------------------------------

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
    // job_activity and size_activity (7 days) are not read here: the charts
    // fetch their own range (components/dashboard/ActivityCharts.vue).
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const router = useRouter()
const { t } = useI18n()
const loading = ref(true)
const error = ref<string | null>(null)
const data = ref<DashboardData | null>(null)
const recentJobs = ref<Job[]>([])
const activityCharts = useTemplateRef<InstanceType<typeof ActivityCharts>>('activityCharts')
const fleetHealth = useTemplateRef<InstanceType<typeof FleetHealth>>('fleetHealth')
const backupCalendar = useTemplateRef<InstanceType<typeof BackupCalendar>>('backupCalendar')

// ---------------------------------------------------------------------------
// Data fetching — dashboard aggregates + last 5 jobs in parallel
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): two live
// refreshes, or a live refresh and the refresh button, may answer out of order.
const beginRequest = requestOrder()

async function fetchAll({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    // The fleet health, the activity charts and the calendar load their own
    // data alongside.
    void fleetHealth.value?.refresh({ quiet })
    void activityCharts.value?.refresh({ quiet })
    void backupCalendar.value?.refresh({ quiet })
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
        <div class="flex items-center justify-between">
            <div>
                <h1 class="text-2xl font-semibold tracking-tight">{{ t('dashboard.title') }}</h1>
                <p class="mt-1 text-sm text-muted-foreground">
                    {{ t('dashboard.subtitle') }}
                </p>
            </div>
            <RefreshButton live :loading="loading" :refresh="fetchAll" />
        </div>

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

        <!-- ── Fleet health: headline, needs attention, machine tiles ──────────── -->
        <FleetHealth ref="fleetHealth" />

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

        <!-- ── Activity charts ─────────────────────────────────────────────────── -->
        <ActivityCharts ref="activityCharts" />

        <!-- ── Backup calendar: a year of the fleet's backups ─────────────────── -->
        <BackupCalendar ref="backupCalendar" />

        <!-- ── Recent jobs ────────────────────────────────────────────────────── -->
        <Card>
            <CardHeader>
                <CardTitle class="text-sm font-medium">{{ t('dashboard.recentJobs') }}</CardTitle>
            </CardHeader>
            <CardContent class="p-0 overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{{ t('dashboard.policy') }}</TableHead>
                            <TableHead>{{ t('dashboard.type') }}</TableHead>
                            <TableHead>{{ t('dashboard.agent') }}</TableHead>
                            <TableHead>{{ t('dashboard.status') }}</TableHead>
                            <TableHead>{{ t('dashboard.started') }}</TableHead>
                            <TableHead>{{ t('dashboard.duration') }}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>

                        <!-- Loading skeletons -->
                        <template v-if="loading">
                            <TableRow v-for="n in 5" :key="n">
                                <TableCell v-for="col in 6" :key="col">
                                    <Skeleton class="w-full h-4" />
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Empty state -->
                        <template v-else-if="recentJobs.length === 0">
                            <TableRow>
                                <TableCell colspan="6">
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
                                </TableCell>
                            </TableRow>
                        </template>

                        <!-- Data rows -->
                        <template v-else>
                            <TableRow v-for="job in recentJobs" :key="job.id"
                                class="cursor-pointer hover:bg-muted/50"
                                tabindex="0"
                                role="link"
                                :aria-label="t('dashboard.viewJob', { name: job.policy_name })"
                                @click="router.push(`/jobs/${job.id}`)"
                                @keyup.enter="router.push(`/jobs/${job.id}`)">
                                <TableCell class="font-medium">{{ job.policy_name }}</TableCell>
                                <TableCell>
                                    <Badge variant="outline" class="capitalize">{{ jobTypeLabel(job.type) }}</Badge>
                                </TableCell>
                                <TableCell class="text-muted-foreground">{{ job.agent_name }}</TableCell>
                                <TableCell>
                                    <StatusBadge v-bind="jobBadge(job)" />
                                </TableCell>
                                <TableCell class="text-sm text-muted-foreground">
                                    <TimeAgo :value="job.started_at" />
                                </TableCell>
                                <TableCell class="text-sm text-muted-foreground font-mono">
                                    {{ formatElapsed(job.started_at, job.ended_at) }}
                                </TableCell>
                            </TableRow>
                        </template>

                    </TableBody>
                </Table>
            </CardContent>
        </Card>

    </div>
</template>
