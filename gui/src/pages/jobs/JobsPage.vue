<script setup lang="ts">
import { ref, onMounted, computed, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { BriefcaseBusiness } from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Job, JobStatus, JobType } from '@/types'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { formatElapsed } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface JobListResponse {
    items: Job[]
    total: number
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const router = useRouter()
const route = useRoute()
const { t } = useI18n()

const jobs = ref<Job[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)

const pageSize = 50

// Initialise filters and page from the URL query string so that state is
// preserved when the user navigates back from a job detail page.
const statusFilter = ref<JobStatus | 'all'>((route.query.status as JobStatus | 'all') || 'all')
const typeFilter = ref<JobType | 'all'>((route.query.type as JobType | 'all') || 'all')
const policyIdFilter = ref<string>((route.query.policy_id as string) || '')
const agentIdFilter = ref<string>((route.query.agent_id as string) || '')
const destinationIdFilter = ref<string>((route.query.destination_id as string) || '')
const page = ref(Number(route.query.page) || 1)

// ---------------------------------------------------------------------------
// Computed
// ---------------------------------------------------------------------------

const offset = computed(() => (page.value - 1) * pageSize)

// On a phone: policy and status on top, then type, agent, start and duration.
const columns = computed<ListColumn[]>(() => [
    { key: 'policy', label: t('jobs.colPolicy'), mobile: 'title', class: 'font-medium' },
    { key: 'type', label: t('jobs.colType') },
    { key: 'agent', label: t('jobs.colAgent'), class: 'text-muted-foreground' },
    { key: 'status', label: t('jobs.colStatus'), mobile: 'status' },
    { key: 'started', label: t('jobs.colStarted'), class: 'text-sm text-muted-foreground' },
    { key: 'duration', label: t('jobs.colDuration'), class: 'text-sm text-muted-foreground font-mono' },
])
const totalPages = computed(() => Math.ceil(total.value / pageSize))

// ---------------------------------------------------------------------------
// Helpers — imported from @/lib/jobUtils
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// URL sync — keep query string in sync with filter/page state
// ---------------------------------------------------------------------------

function syncUrl() {
    const query: Record<string, string> = {}
    if (statusFilter.value !== 'all') query.status = statusFilter.value
    if (typeFilter.value !== 'all') query.type = typeFilter.value
    if (policyIdFilter.value) query.policy_id = policyIdFilter.value
    if (agentIdFilter.value) query.agent_id = agentIdFilter.value
    if (destinationIdFilter.value) query.destination_id = destinationIdFilter.value
    if (page.value > 1) query.page = String(page.value)
    router.replace({ query })
}

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): a live
// refresh may answer after a page or filter change.
const beginRequest = requestOrder()

async function fetchJobs({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    syncUrl()
    try {
        const params = new URLSearchParams({ limit: String(pageSize), offset: String(offset.value) })
        if (statusFilter.value !== 'all') params.set('status', statusFilter.value)
        if (typeFilter.value !== 'all') params.set('type', typeFilter.value)
        if (policyIdFilter.value) params.set('policy_id', policyIdFilter.value)
        if (agentIdFilter.value) params.set('agent_id', agentIdFilter.value)
        if (destinationIdFilter.value) params.set('destination_id', destinationIdFilter.value)
        const res = await api<ApiResponse<JobListResponse>>(`/api/v1/jobs?${params}`)
        if (!request.show()) return
        jobs.value = res.data.items
        total.value = res.data.total
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('jobs.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

// Re-fetch when filters change; reset to page 1.
watch([statusFilter, typeFilter], () => {
    page.value = 1
    fetchJobs()
})

async function goToPage(p: number) {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    await fetchJobs()
}

onMounted(fetchJobs)

// Refresh in place when a job is created or changes on the server.
useLiveRefresh('jobs', fetchJobs)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('jobs.title')" :description="t('jobs.subtitle')">
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="fetchJobs" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Filter bar -->
        <div class="flex flex-wrap items-center gap-3">
            <Select v-model="statusFilter">
                <SelectTrigger class="w-40">
                    <SelectValue :placeholder="t('jobs.allStatuses')" />
                </SelectTrigger>
                <SelectContent>
                    <SelectItem value="all">{{ t('jobs.allStatuses') }}</SelectItem>
                    <SelectItem value="pending">{{ t('status.pending') }}</SelectItem>
                    <SelectItem value="waiting">{{ t('status.waiting') }}</SelectItem>
                    <SelectItem value="running">{{ t('status.running') }}</SelectItem>
                    <SelectItem value="succeeded">{{ t('status.succeeded') }}</SelectItem>
                    <SelectItem value="failed">{{ t('status.failed') }}</SelectItem>
                    <SelectItem value="cancelled">{{ t('status.cancelled') }}</SelectItem>
                    <SelectItem value="interrupted">{{ t('status.interrupted') }}</SelectItem>
                </SelectContent>
            </Select>

            <Select v-model="typeFilter">
                <SelectTrigger class="w-40">
                    <SelectValue :placeholder="t('jobs.allTypes')" />
                </SelectTrigger>
                <SelectContent>
<SelectItem value="all">{{ t('jobs.allTypes') }}</SelectItem>
                    <SelectItem value="backup">{{ t('jobType.backup') }}</SelectItem>
                    <SelectItem value="restore">{{ t('jobType.restore') }}</SelectItem>
                    <SelectItem value="retention">{{ t('jobType.retention') }}</SelectItem>
                    <SelectItem value="check">{{ t('jobType.check') }}</SelectItem>
                    <SelectItem value="repair">{{ t('jobType.repair') }}</SelectItem>
                </SelectContent>
            </Select>

            <!-- Result count -->
            <span v-if="!loading" class="text-sm text-muted-foreground">
                {{ t('jobs.count', total, { named: { n: total } }) }}
            </span>
        </div>

        <ResponsiveList :items="jobs" :columns="columns" :loading="loading" :label="t('jobs.title')"
            :to="(job) => `/jobs/${job.id}`" :row-label="(job) => t('jobs.viewJob', { name: job.policy_name })">
            <!-- A maintenance job has no policy: its card is titled by its type -->
            <template #policy="{ item: job, card }">{{ job.policy_name || (card ? jobTypeLabel(job.type) : '') }}</template>
            <template #type="{ item: job, card }">
                <Badge v-if="!card || job.policy_name" variant="outline">{{ jobTypeLabel(job.type) }}</Badge>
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
                <div class="flex flex-col items-center justify-center gap-3 py-16 text-center">
                    <div class="p-4 rounded-full bg-muted">
                        <BriefcaseBusiness class="w-10 h-10 text-muted-foreground" />
                    </div>
                    <div>
                        <p class="font-medium">{{ t('jobs.empty') }}</p>
                        <p class="mt-1 text-sm text-muted-foreground">
                            {{ t('jobs.emptyDetail') }}
                        </p>
                    </div>
                </div>
            </template>
        </ResponsiveList>

        <!-- Pagination -->
        <div v-if="!loading && totalPages > 1" class="flex items-center justify-between text-sm text-muted-foreground">
            <span>
                {{ t('jobs.showing', {
                    from: offset + 1,
                    to: Math.min(offset + pageSize, total),
                    total,
                }) }}
            </span>
            <div class="flex items-center gap-2">
                <Button variant="outline" size="sm" :disabled="page === 1" @click="goToPage(page - 1)">
                    {{ t('agents.previous') }}
                </Button>
                <span class="px-2">{{ page }} / {{ totalPages }}</span>
                <Button variant="outline" size="sm" :disabled="page === totalPages" @click="goToPage(page + 1)">
                    {{ t('agents.next') }}
                </Button>
            </div>
        </div>

    </div>
</template>