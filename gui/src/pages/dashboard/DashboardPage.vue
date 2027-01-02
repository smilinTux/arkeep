<script setup lang="ts">
import { ref, computed, onMounted, useTemplateRef } from 'vue'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Server, ShieldCheck, BriefcaseBusiness, Camera, AlertCircle, CheckCircle, XCircle } from '@lucide/vue'
import { useI18n } from 'vue-i18n'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import ServerBackupStatus from '@/components/shared/ServerBackupStatus.vue'
import { useAuthStore } from '@/stores/auth'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Job } from '@/types'
import { jobTypeLabel } from '@/lib/jobUtils'
import { formatBytes } from '@/lib/format'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import JobRunStatus from '@/components/jobs/JobRunStatus.vue'
import LiveDuration from '@/components/shared/LiveDuration.vue'
import ActivityCharts from '@/components/dashboard/ActivityCharts.vue'
import FleetHealth from '@/components/dashboard/FleetHealth.vue'
import BackupCalendar from '@/components/shared/BackupCalendar.vue'
import OnboardingChecklist from '@/components/onboarding/OnboardingChecklist.vue'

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
    // Restore tests (ADR 0033): policies with the tests on, and how many of
    // them failed their last one, are overdue, or could not test everything.
    // A policy counts once, in this order.
    restore_tests_enabled: number
    restore_tests_failed: number
    restore_tests_overdue: number
    restore_tests_incomplete: number
    // job_activity and size_activity (7 days) are not read here: the charts
    // fetch their own range (components/dashboard/ActivityCharts.vue).
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const { t } = useI18n()
const loading = ref(true)
const error = ref<string | null>(null)
const data = ref<DashboardData | null>(null)
const recentJobs = ref<Job[]>([])

// The restore tests that did not fail but leave something untested.
const restoreTestWarnings = computed(() => {
    const overdue = data.value?.restore_tests_overdue ?? 0
    const incomplete = data.value?.restore_tests_incomplete ?? 0
    return [
        ...(overdue > 0 ? [t('dashboard.restoreTestsOverdue', overdue)] : []),
        ...(incomplete > 0 ? [t('dashboard.restoreTestsIncomplete', incomplete)] : []),
    ]
})

// On a phone: policy and status on top, then type, agent, start and duration.
const recentJobColumns = computed<ListColumn[]>(() => [
    { key: 'policy', label: t('dashboard.policy'), mobile: 'title', class: 'font-medium' },
    { key: 'type', label: t('dashboard.type') },
    { key: 'agent', label: t('dashboard.agent'), class: 'text-muted-foreground' },
    { key: 'status', label: t('dashboard.status'), mobile: 'status' },
    { key: 'started', label: t('dashboard.started'), class: 'text-sm text-muted-foreground' },
    { key: 'duration', label: t('dashboard.duration'), from: 'xl', class: 'text-sm text-muted-foreground font-mono' },
])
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

const authStore = useAuthStore()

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

        <!-- Restore tests (ADR 0033): a backup that could not be restored, or
             that nothing tested lately -->
        <Alert v-if="(data?.restore_tests_failed ?? 0) > 0" variant="destructive" data-testid="restore-tests-failed">
            <AlertCircle class="size-4" />
            <AlertDescription class="flex flex-wrap items-center gap-x-2">
                {{ t('dashboard.restoreTestsFailed', data?.restore_tests_enabled ?? 0, {
                    named: { failed: data?.restore_tests_failed },
                }) }}
                <RouterLink to="/policies" class="underline underline-offset-4 font-medium">{{ t('dashboard.viewPolicies') }}</RouterLink>
            </AlertDescription>
        </Alert>
        <Alert v-if="restoreTestWarnings.length" variant="warning" data-testid="restore-tests-warning">
            <AlertTriangle class="size-4" />
            <AlertDescription class="flex flex-wrap items-center gap-x-2">
                <span v-for="warning in restoreTestWarnings" :key="warning">{{ warning }}</span>
                <RouterLink to="/policies" class="underline underline-offset-4 font-medium">{{ t('dashboard.viewPolicies') }}</RouterLink>
            </AlertDescription>
        </Alert>

        <!-- Getting started, for admins, until the first restore is tested -->
        <OnboardingChecklist />

        <!-- ── Fleet health: headline, needs attention, machine tiles ──────────── -->
        <FleetHealth ref="fleetHealth" />

        <!-- Arkeep's own backup and recovery kit (ADR 0033), admins only. -->
        <ServerBackupStatus v-if="authStore.isAdmin" />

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
                        <JobRunStatus :job="job" />
                    </template>
                    <template #started="{ item: job }">
                        <TimeAgo :value="job.started_at" />
                    </template>
                    <template #duration="{ item: job }">
                        <LiveDuration :started-at="job.started_at" :ended-at="job.ended_at" :live="job.status === 'running'" />
                    </template>
                    <template #empty>
                        <EmptyState :icon="BriefcaseBusiness" :title="t('dashboard.noJobs')" :description="t('dashboard.noJobsDetail')" compact />
                    </template>
                </ResponsiveList>
            </CardContent>
        </Card>

    </div>
</template>
