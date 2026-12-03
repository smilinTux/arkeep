<script setup lang="ts">
import { ref, onMounted, computed, watch } from 'vue'
import { useRouter, useRoute, type LocationQuery } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} from '@/components/ui/table'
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
import { Skeleton } from '@/components/ui/skeleton'
import { BriefcaseBusiness, FilterX } from '@lucide/vue'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import DateRangeFilter from '@/components/shared/DateRangeFilter.vue'
import { dayRangeFromQuery, dayRangeToInstants, type DayRange } from '@/lib/dateRange'
import { formatCount } from '@/lib/format'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Job, JobStatus, JobType } from '@/types'
import { jobBadge, jobTypeLabel } from '@/lib/jobUtils'
import { formatDateTime, formatElapsed } from '@/lib/format'
import StatusBadge from '@/components/shared/StatusBadge.vue'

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
// preserved when the user navigates back from a job detail page, and a
// filtered list can be linked to.
const statusFilter = ref<JobStatus | 'all'>((route.query.status as JobStatus | 'all') || 'all')
const typeFilter = ref<JobType | 'all'>((route.query.type as JobType | 'all') || 'all')
const policyIdFilter = ref<string>((route.query.policy_id as string) || '')
const agentIdFilter = ref<string>((route.query.agent_id as string) || '')
const destinationIdFilter = ref<string>((route.query.destination_id as string) || '')
const dateRange = ref<DayRange | null>(dayRangeFromQuery(route.query.from, route.query.to))
const page = ref(Number(route.query.page) || 1)

// The statuses and types offered, in the order they are shown.
const STATUSES: JobStatus[] = ['running', 'pending', 'waiting', 'succeeded', 'failed', 'interrupted', 'cancelled']
const TYPES: JobType[] = ['backup', 'restore', 'retention', 'check', 'repair', 'prune']

// ---------------------------------------------------------------------------
// Computed
// ---------------------------------------------------------------------------

const offset = computed(() => (page.value - 1) * pageSize)
const totalPages = computed(() => Math.ceil(total.value / pageSize))

const hasFilters = computed(() => statusFilter.value !== 'all' || typeFilter.value !== 'all'
    || !!policyIdFilter.value || !!agentIdFilter.value || !!destinationIdFilter.value || !!dateRange.value)

function clearFilters() {
    statusFilter.value = 'all'
    typeFilter.value = 'all'
    policyIdFilter.value = ''
    agentIdFilter.value = ''
    destinationIdFilter.value = ''
    dateRange.value = null
}

// ---------------------------------------------------------------------------
// URL sync — keep query string in sync with filter/page state
// ---------------------------------------------------------------------------

// urlQuery returns the query string of the filters and page.
function urlQuery(): Record<string, string> {
    const query: Record<string, string> = {}
    if (statusFilter.value !== 'all') query.status = statusFilter.value
    if (typeFilter.value !== 'all') query.type = typeFilter.value
    if (policyIdFilter.value) query.policy_id = policyIdFilter.value
    if (agentIdFilter.value) query.agent_id = agentIdFilter.value
    if (destinationIdFilter.value) query.destination_id = destinationIdFilter.value
    if (dateRange.value) {
        query.from = dateRange.value.from
        query.to = dateRange.value.to
    }
    if (page.value > 1) query.page = String(page.value)
    return query
}

function syncUrl() {
    router.replace({ query: urlQuery() })
}

// readQuery sets the filters and page from a query string.
function readQuery(q: LocationQuery) {
    statusFilter.value = (q.status as JobStatus | 'all') || 'all'
    typeFilter.value = (q.type as JobType | 'all') || 'all'
    policyIdFilter.value = (q.policy_id as string) || ''
    agentIdFilter.value = (q.agent_id as string) || ''
    destinationIdFilter.value = (q.destination_id as string) || ''
    dateRange.value = dayRangeFromQuery(q.from, q.to)
    page.value = Number(q.page) || 1
}

function filterKey(): string {
    return JSON.stringify([statusFilter.value, typeFilter.value, policyIdFilter.value, agentIdFilter.value,
        destinationIdFilter.value, dateRange.value])
}

// filterParams returns the API parameters of the filters. The counts take
// the same ones: the server leaves out a facet's own filter when counting it.
function filterParams(): URLSearchParams {
    const params = new URLSearchParams()
    if (statusFilter.value !== 'all') params.set('status', statusFilter.value)
    if (typeFilter.value !== 'all') params.set('type', typeFilter.value)
    if (policyIdFilter.value) params.set('policy_id', policyIdFilter.value)
    if (agentIdFilter.value) params.set('agent_id', agentIdFilter.value)
    if (destinationIdFilter.value) params.set('destination_id', destinationIdFilter.value)
    if (dateRange.value) {
        const { from, to } = dayRangeToInstants(dateRange.value)
        params.set('from', from)
        params.set('to', to)
    }
    return params
}

// ---------------------------------------------------------------------------
// Counts: how many jobs each status and type would list with the other
// filters kept. They only label the filters, so a failure leaves them out.
// ---------------------------------------------------------------------------

interface JobCounts {
    status: Partial<Record<JobStatus, number>>
    type: Partial<Record<JobType, number>>
}

const counts = ref<JobCounts | null>(null)
const beginCountsRequest = requestOrder()

async function fetchCounts() {
    const request = beginCountsRequest()
    try {
        const res = await api<ApiResponse<JobCounts>>(`/api/v1/jobs/counts?${filterParams()}`)
        if (request.show()) counts.value = res.data
    } catch {
        if (!request.stale) counts.value = null
    }
}

const allCount = computed(() => counts.value
    ? Object.values(counts.value.status).reduce((sum, n) => sum + (n ?? 0), 0)
    : null)

// A status is offered when some job has it, or when it is the one picked.
const shownStatuses = computed(() => STATUSES.filter((s) =>
    !counts.value || (counts.value.status[s] ?? 0) > 0 || statusFilter.value === s))

function statusCount(s: JobStatus): number | null {
    return counts.value ? counts.value.status[s] ?? 0 : null
}

function typeCount(s: JobType): number | null {
    return counts.value ? counts.value.type[s] ?? 0 : null
}

// ---------------------------------------------------------------------------
// Names of the agent, policy and destination picked in the URL, so their
// pickers show a name rather than an empty field.
// ---------------------------------------------------------------------------

const labels = ref({ agent: '', policy: '', destination: '' })

async function loadLabel(kind: keyof typeof labels.value, id: string) {
    if (!id) return
    try {
        const res = await api<ApiResponse<{ name: string }>>(`/api/v1/${kind === 'policy' ? 'policies' : `${kind}s`}/${id}`)
        labels.value = { ...labels.value, [kind]: res.data.name }
    } catch {
        // The picker shows its placeholder; the filter still applies.
    }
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
    void fetchCounts()
    try {
        const params = filterParams()
        params.set('limit', String(pageSize))
        params.set('offset', String(offset.value))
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
// A link to another filtered list while this page is open (the same route,
// so the page is not mounted again) sets the filters it carries.
let pageFromLink: number | null = null
watch([statusFilter, typeFilter, policyIdFilter, agentIdFilter, destinationIdFilter, dateRange], () => {
    page.value = pageFromLink ?? 1
    pageFromLink = null
    fetchJobs()
})

watch(() => route.query, (q) => {
    const wanted = new URLSearchParams(q as Record<string, string>).toString()
    if (wanted === new URLSearchParams(urlQuery()).toString()) return
    const before = filterKey()
    readQuery(q)
    loadLabels()
    if (filterKey() === before) fetchJobs()
    else pageFromLink = page.value
})

async function goToPage(p: number) {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    await fetchJobs()
}

function loadLabels() {
    void loadLabel('agent', agentIdFilter.value)
    void loadLabel('policy', policyIdFilter.value)
    void loadLabel('destination', destinationIdFilter.value)
}

onMounted(() => {
    void fetchJobs()
    loadLabels()
})

// Refresh in place when a job is created or changes on the server.
useLiveRefresh('jobs', fetchJobs)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <div class="flex items-center justify-between">
            <div>
                <h1 class="text-2xl font-semibold tracking-tight">{{ t('jobs.title') }}</h1>
                <p class="mt-1 text-sm text-muted-foreground">
                    {{ t('jobs.subtitle') }}
                </p>
            </div>
            <div class="flex items-center gap-2">
                <RefreshButton live :loading="loading" :refresh="fetchJobs" />
            </div>
        </div>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Filters: status chips with counts, then the other filters -->
        <section class="flex flex-col gap-3" :aria-label="t('jobFilters.label')">
            <div role="group" :aria-label="t('jobs.colStatus')"
                class="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-0.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
                <button v-for="s in (['all', ...shownStatuses] as const)" :key="s" type="button"
                    :data-testid="`status-filter-${s}`" :aria-pressed="statusFilter === s"
                    class="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-full border px-3 text-sm transition-colors outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                    :class="statusFilter === s
                        ? 'border-primary/40 bg-primary/10 font-medium text-primary-text'
                        : 'bg-card text-muted-foreground hover:bg-muted hover:text-foreground'"
                    @click="statusFilter = s">
                    {{ s === 'all' ? t('jobFilters.all') : t(`status.${s}`) }}
                    <span v-if="(s === 'all' ? allCount : statusCount(s)) !== null"
                        class="rounded-full bg-muted px-1.5 text-xs tabular-nums text-muted-foreground">
                        {{ formatCount((s === 'all' ? allCount : statusCount(s)) ?? 0) }}
                    </span>
                </button>
            </div>

            <div class="grid grid-cols-2 gap-2 lg:grid-cols-[repeat(5,minmax(0,1fr))_auto] lg:items-center">
                <Select v-model="typeFilter">
                    <SelectTrigger class="w-full" :aria-label="t('jobs.colType')" data-testid="type-filter">
                        <SelectValue :placeholder="t('jobs.allTypes')" />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">{{ t('jobs.allTypes') }}</SelectItem>
                        <SelectItem v-for="ty in TYPES" :key="ty" :value="ty">
                            {{ t(`jobType.${ty}`) }}
                            <span v-if="typeCount(ty) !== null" class="tabular-nums text-muted-foreground">{{ formatCount(typeCount(ty) ?? 0) }}</span>
                        </SelectItem>
                    </SelectContent>
                </Select>

                <AsyncCombobox endpoint="/api/v1/agents" :model-value="agentIdFilter" :initial-label="labels.agent"
                    :placeholder="t('jobFilters.anyAgent')" allow-clear class="w-full" data-testid="agent-filter"
                    @update:model-value="agentIdFilter = $event" />
                <AsyncCombobox endpoint="/api/v1/policies" :model-value="policyIdFilter" :initial-label="labels.policy"
                    :placeholder="t('jobFilters.anyPolicy')" allow-clear class="w-full" data-testid="policy-filter"
                    @update:model-value="policyIdFilter = $event" />
                <AsyncCombobox endpoint="/api/v1/destinations" :model-value="destinationIdFilter" :initial-label="labels.destination"
                    :placeholder="t('jobFilters.anyDestination')" allow-clear class="w-full" data-testid="destination-filter"
                    @update:model-value="destinationIdFilter = $event" />
                <DateRangeFilter v-model="dateRange" class="col-span-2 w-full lg:col-span-1" />

                <div class="col-span-2 flex min-h-9 items-center justify-between gap-3 lg:col-span-1 lg:justify-end">
                    <span v-if="!loading" class="text-sm text-muted-foreground" aria-live="polite">
                        {{ t('jobs.count', total, { named: { n: total } }) }}
                    </span>
                    <Button v-if="hasFilters" variant="ghost" size="sm" data-testid="clear-filters" @click="clearFilters">
                        <FilterX class="size-4" />
                        {{ t('jobFilters.clear') }}
                    </Button>
                </div>
            </div>
        </section>

        <!-- Table -->
        <div class="border rounded-md overflow-x-auto">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{{ t('jobs.colPolicy') }}</TableHead>
                        <TableHead>{{ t('jobs.colType') }}</TableHead>
                        <TableHead>{{ t('jobs.colAgent') }}</TableHead>
                        <TableHead>{{ t('jobs.colStatus') }}</TableHead>
                        <TableHead>{{ t('jobs.colStarted') }}</TableHead>
                        <TableHead>{{ t('jobs.colDuration') }}</TableHead>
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
                    <template v-else-if="jobs.length === 0">
                        <TableRow>
                            <TableCell colspan="6">
                                <div class="flex flex-col items-center justify-center gap-3 py-16 text-center">
                                    <div class="p-4 rounded-full bg-muted">
                                        <BriefcaseBusiness class="w-10 h-10 text-muted-foreground" />
                                    </div>
                                    <div>
                                        <p class="font-medium">{{ hasFilters ? t('jobFilters.noMatch') : t('jobs.empty') }}</p>
                                        <p class="mt-1 text-sm text-muted-foreground">
                                            {{ hasFilters ? t('jobFilters.noMatchDetail') : t('jobs.emptyDetail') }}
                                        </p>
                                    </div>
                                    <Button v-if="hasFilters" variant="outline" size="sm" @click="clearFilters">
                                        <FilterX class="size-4" />
                                        {{ t('jobFilters.clear') }}
                                    </Button>
                                </div>
                            </TableCell>
                        </TableRow>
                    </template>

                    <!-- Data rows -->
                    <template v-else>
                        <TableRow v-for="job in jobs" :key="job.id"
                            class="cursor-pointer hover:bg-muted/50"
                            tabindex="0"
                            role="link"
                            :aria-label="t('jobs.viewJob', { name: job.policy_name })"
                            @click="router.push(`/jobs/${job.id}`)"
                            @keyup.enter="router.push(`/jobs/${job.id}`)">
                            <TableCell class="font-medium">{{ job.policy_name }}</TableCell>
                            <TableCell>
                                <Badge variant="outline">{{ jobTypeLabel(job.type) }}</Badge>
                            </TableCell>
                            <TableCell class="text-muted-foreground">{{ job.agent_name }}</TableCell>
                            <TableCell>
                                <StatusBadge v-bind="jobBadge(job.status)" />
                            </TableCell>
                            <TableCell class="text-sm text-muted-foreground">
                                {{ formatDateTime(job.started_at) }}
                            </TableCell>
                            <TableCell class="text-sm text-muted-foreground font-mono">
                                {{ formatElapsed(job.started_at, job.ended_at) }}
                            </TableCell>
                        </TableRow>
                    </template>
                </TableBody>
            </Table>
        </div>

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