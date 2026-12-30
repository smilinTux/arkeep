<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useRoute, useRouter, type LocationQuery } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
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
import { Camera, GitCompareArrows, Info, Layers, List, MoreHorizontal, Pin, RefreshCcw, RotateCcw, SearchX, Trash2, X } from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import BulkActionBar from '@/components/shared/BulkActionBar.vue'
import BulkSummary from '@/components/shared/BulkSummary.vue'
import { useSelection } from '@/composables/useSelection'
import { runBulk, summarize, type BulkSummaryData } from '@/lib/bulk'
import type { PageAction } from '@/components/shared/pageActions'
import { toast } from '@/composables/useToast'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Destination, PaginatedResponse, Snapshot, SyncDestinationResponse } from '@/types'
import { summariseSync } from '@/lib/syncSummary'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import PinBadge from '@/components/snapshots/PinBadge.vue'
import SnapshotDetailsSheet from '@/components/snapshots/SnapshotDetailsSheet.vue'
import SnapshotGroupRow from '@/components/snapshots/SnapshotGroupRow.vue'
import { EMPTY_VALUE, formatBytes, formatCount } from '@/lib/format'
import {
    groupByPolicy,
    NO_POLICY,
    timelineStart,
    TIMELINE_DAYS,
    type SnapshotGroup,
    type SnapshotGroupsResponse,
} from '@/lib/snapshotGroups'
import { cn } from '@/lib/utils'
import TimeAgo from '@/components/shared/TimeAgo.vue'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface SnapshotListResponse {
    items: Snapshot[]
    total: number
}

/** grouped: by policy and host (the default); list: one row per snapshot. */
type SnapshotView = 'grouped' | 'list'

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const authStore = useAuthStore()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const view = ref<SnapshotView>(route.query.view === 'list' ? 'list' : 'grouped')

// The list view on a phone: policy, then destination, snapshot ID, size and
// age; the size added stays in the details.
const columns = computed<ListColumn[]>(() => [
    { key: 'policy', label: t('snapshots.colPolicy'), mobile: 'title' },
    { key: 'destination', label: t('snapshots.colDestination'), class: 'text-muted-foreground' },
    { key: 'snapshotId', label: t('snapshots.colSnapshotId') },
    { key: 'size', label: t('snapshots.colSize'), title: t('snapshots.colSizeTitle'), from: 'lg', class: 'text-sm text-muted-foreground' },
    { key: 'added', label: t('snapshots.colAdded'), title: t('snapshots.colAddedTitle'), from: 'xl', mobile: 'hidden', class: 'text-sm text-muted-foreground' },
    { key: 'created', label: t('snapshots.colCreated'), class: 'text-sm text-muted-foreground' },
])

const snapshots = ref<Snapshot[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)

// Groups
const groups = ref<SnapshotGroup[]>([])
const timelineFrom = ref<Date>(timelineStart(TIMELINE_DAYS))
const policyGroups = computed(() => groupByPolicy(groups.value))
const groupedTotal = computed(() => groups.value.reduce((sum, g) => sum + g.count, 0))
const groupedHosts = computed(() => new Set(groups.value.map((g) => g.hostname)).size)
const groupedSize = computed(() => groups.value.reduce((sum, g) => sum + g.size_bytes, 0))
// Changes on every reload so open groups reload their snapshots too.
const refreshKey = ref(0)

// Pagination
const page = ref(Number(route.query.page) || 1)
const pageSize = 50
const offset = computed(() => (page.value - 1) * pageSize)
const totalPages = computed(() => Math.ceil(total.value / pageSize))

// Filters: an empty string means "no filter". policy_id is a policy, or
// NO_POLICY for imported snapshots of no policy.
const policyFilter = ref((route.query.policy_id as string) || '')
const destinationFilter = ref((route.query.destination_id as string) || '')
const hostFilter = ref((route.query.hostname as string) || '')
const pinnedOnly = ref(route.query.pinned === 'true')
const hasFilters = computed(() => !!(policyFilter.value || destinationFilter.value || hostFilter.value || pinnedOnly.value))

// Names of the policy and destination picked in the URL, so their pickers
// show a name rather than an empty field.
const labels = ref({ policy: '', destination: '' })

// Details sheet
const detailsSheetOpen = ref(false)
const detailsSnapshot = ref<Snapshot | null>(null)

// Restore sheet
const restoreSheetOpen = ref(false)
const restoreSnapshot = ref<Snapshot | null>(null)

// Sync
const syncLoading = ref(false)

const headerActions = computed<PageAction[]>(() => [{
    key: 'sync-snapshots',
    label: destinationFilter.value ? t('snapshots.syncDestination') : t('snapshots.syncAll'),
    icon: RefreshCcw,
    busy: syncLoading.value,
    hint: destinationFilter.value ? t('snapshots.syncThisTitle') : t('snapshots.syncAllTitle'),
    hidden: !authStore.isAdmin,
    onSelect: syncSnapshots,
}])

// Delete dialog
const deleteDialogOpen = ref(false)
const snapshotToDelete = ref<Snapshot | null>(null)
const deleteLoading = ref(false)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function abbreviate(id: string | undefined): string {
    if (!id) return EMPTY_VALUE
    return id.slice(0, 8)
}

function filterParams(): URLSearchParams {
    const params = new URLSearchParams()
    if (policyFilter.value) params.set('policy_id', policyFilter.value)
    if (destinationFilter.value) params.set('destination_id', destinationFilter.value)
    if (hostFilter.value) params.set('hostname', hostFilter.value)
    if (pinnedOnly.value) params.set('pinned', 'true')
    return params
}

// ---------------------------------------------------------------------------
// URL: the view, the filters and the page are in the query string
// ---------------------------------------------------------------------------

function urlQuery(): Record<string, string> {
    const query: Record<string, string> = Object.fromEntries(filterParams())
    if (view.value === 'list') {
        query.view = 'list'
        if (page.value > 1) query.page = String(page.value)
    }
    return query
}

function readQuery(q: LocationQuery) {
    view.value = q.view === 'list' ? 'list' : 'grouped'
    policyFilter.value = (q.policy_id as string) || ''
    destinationFilter.value = (q.destination_id as string) || ''
    hostFilter.value = (q.hostname as string) || ''
    pinnedOnly.value = q.pinned === 'true'
    page.value = Number(q.page) || 1
}

function stateKey(): string {
    return JSON.stringify([view.value, policyFilter.value, destinationFilter.value, hostFilter.value, pinnedOnly.value])
}

async function loadLabel(kind: 'policy' | 'destination', id: string) {
    if (!id || id === NO_POLICY) return
    try {
        const res = await api<ApiResponse<{ name: string }>>(`/api/v1/${kind === 'policy' ? 'policies' : 'destinations'}/${id}`)
        labels.value = { ...labels.value, [kind]: res.data.name }
    } catch {
        // The picker shows its placeholder; the filter still applies.
    }
}

function loadLabels() {
    void loadLabel('policy', policyFilter.value)
    void loadLabel('destination', destinationFilter.value)
}

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): a live
// refresh may answer after a page, sort or filter change.
const beginRequest = requestOrder()

async function fetchSnapshots({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const params = filterParams()
        params.set('limit', String(pageSize))
        params.set('offset', String(offset.value))

        const res = await api<ApiResponse<SnapshotListResponse>>(`/api/v1/snapshots?${params}`)
        if (!request.show()) return
        snapshots.value = res.data.items
        total.value = res.data.total
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('snapshots.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

async function fetchGroups({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const params = filterParams()
        params.set('timeline_from', timelineStart(TIMELINE_DAYS).toISOString())
        params.set('timeline_days', String(TIMELINE_DAYS))
        const res = await api<ApiResponse<SnapshotGroupsResponse>>(`/api/v1/snapshots/groups?${params}`)
        if (!request.show()) return
        groups.value = res.data.items
        timelineFrom.value = new Date(res.data.timeline_from)
        refreshKey.value++
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('snapshots.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

// refresh reloads the view shown and keeps the URL in step with it.
function refresh(options: FetchOptions = {}) {
    router.replace({ query: urlQuery() })
    return view.value === 'list' ? fetchSnapshots(options) : fetchGroups(options)
}

async function goToPage(p: number) {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    await refresh()
}

// A change of view or filter starts again at page 1. A link to another
// filtered list while this page is open (the same route, so the page is not
// mounted again) sets the view, filters and page it carries.
let pageFromLink: number | null = null
watch([view, policyFilter, destinationFilter, hostFilter, pinnedOnly], () => {
    page.value = pageFromLink ?? 1
    pageFromLink = null
    void refresh()
})

watch(() => route.query, (q) => {
    const wanted = new URLSearchParams(q as Record<string, string>).toString()
    if (wanted === new URLSearchParams(urlQuery()).toString()) return
    const before = stateKey()
    readQuery(q)
    loadLabels()
    if (stateKey() === before) void refresh()
    else pageFromLink = page.value
})

function onPolicyPicked(id: string) {
    policyFilter.value = id
    labels.value = { ...labels.value, policy: '' }
}

function onDestinationPicked(id: string) {
    destinationFilter.value = id
    labels.value = { ...labels.value, destination: '' }
}

function clearFilters() {
    policyFilter.value = ''
    destinationFilter.value = ''
    hostFilter.value = ''
    pinnedOnly.value = false
}

// ---------------------------------------------------------------------------
// Details
// ---------------------------------------------------------------------------

function openDetailsSheet(snapshot: Snapshot) {
    detailsSnapshot.value = snapshot
    detailsSheetOpen.value = true
}

// ---------------------------------------------------------------------------
// Restore
// ---------------------------------------------------------------------------

function openRestoreSheet(snapshot: Snapshot) {
    restoreSnapshot.value = snapshot
    restoreSheetOpen.value = true
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------

function openDeleteDialog(snapshot: Snapshot) {
    snapshotToDelete.value = snapshot
    deleteDialogOpen.value = true
}

async function confirmDelete() {
    if (!snapshotToDelete.value) return
    deleteLoading.value = true
    const deletedId = snapshotToDelete.value.id
    try {
        await api(`/api/v1/snapshots/${deletedId}`, { method: 'DELETE' })
        toast.success(t('toast.snapshotDeleted', { id: abbreviate(snapshotToDelete.value.restic_snapshot_id) }))
        deleteDialogOpen.value = false
        snapshotToDelete.value = null
        if (view.value === 'list' && snapshots.value.length === 1 && page.value > 1) {
            page.value--
        }
        await refresh({ quiet: view.value === 'grouped' })
    } catch (e: any) {
        toast.error(e, t('snapshots.deleteFailed'))
    } finally {
        deleteLoading.value = false
    }
}

// ---------------------------------------------------------------------------
// Bulk delete (admins): removes the checked snapshots from Arkeep's list
// ---------------------------------------------------------------------------

const selection = useSelection(snapshots)
const { count: selectedCount, keep, clear: clearSelection, selected } = selection
const bulkBusy = ref(false)
const bulkSummary = ref<BulkSummaryData | null>(null)
const bulkDeleteOpen = ref(false)

async function confirmBulkDelete() {
    bulkDeleteOpen.value = false
    bulkBusy.value = true
    bulkSummary.value = null
    try {
        const result = await runBulk(selected.value,
            (s) => api(`/api/v1/snapshots/${s.id}`, { method: 'DELETE' }), t('snapshots.deleteFailed'))
        bulkSummary.value = summarize(t('common.delete'), result, (s) => abbreviate(s.restic_snapshot_id))
        keep(result.failed.map((f) => f.item))
        await fetchSnapshots({ quiet: true })
        // A page emptied by deletions shows the previous one.
        if (snapshots.value.length === 0 && page.value > 1) await goToPage(page.value - 1)
    } finally {
        bulkBusy.value = false
    }
}

// ---------------------------------------------------------------------------
// Sync
// ---------------------------------------------------------------------------

// enabledDestinationIds pages through every destination and keeps the enabled
// ones — the same set the server's periodic sync covers.
async function enabledDestinationIds(): Promise<string[]> {
    const ids: string[] = []
    for (let offset = 0; ; offset += 100) {
        const res = await api<ApiResponse<PaginatedResponse<Destination>>>(
            `/api/v1/destinations?limit=100&offset=${offset}`)
        ids.push(...res.data.items.filter(d => d.enabled).map(d => d.id))
        if (res.data.items.length === 0 || offset + res.data.items.length >= res.data.total) return ids
    }
}

// syncSnapshots re-reads the repository of the filtered destination — or of
// every enabled destination when no filter is set — so snapshots pruned or
// added outside Arkeep are reflected in the list (issue #288). Destinations
// that cannot be synced right now are reported without stopping the others.
async function syncSnapshots() {
    syncLoading.value = true
    const results: SyncDestinationResponse[] = []
    const failures: string[] = []
    try {
        const ids = destinationFilter.value ? [destinationFilter.value] : await enabledDestinationIds()
        for (const id of ids) {
            try {
                const res = await api<ApiResponse<SyncDestinationResponse>>(
                    `/api/v1/destinations/${id}/sync`, { method: 'POST' })
                results.push(res.data)
            } catch (e: any) {
                failures.push(apiErrorMessage(e, t('snapshots.syncFailedItem')))
            }
        }
        if (results.length > 0) {
            toast.success(t('toast.snapshotsSynced'), { description: summariseSync(results) })
        }
        if (failures.length > 0) {
            toast.error(new Error(ids.length === 1
                ? failures[0]
                : t('snapshots.syncFailures', {
                    failed: failures.length,
                    total: ids.length,
                    errors: failures.join('; '),
                })), t('snapshots.syncFailed'))
        }
        await refresh()
    } catch (e: any) {
        toast.error(e, t('snapshots.syncFailed'))
    } finally {
        syncLoading.value = false
    }
}

onMounted(() => {
    void refresh()
    loadLabels()
})

// Refresh in place when a snapshot changes on the server.
useLiveRefresh('snapshots', refresh)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('snapshots.title')" :description="t('snapshots.subtitle')" :actions="headerActions">
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="refresh" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Filter bar -->
        <div class="flex flex-col gap-3">
            <div class="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
                <div class="grid grid-cols-2 gap-2 sm:flex sm:gap-3">
                    <AsyncCombobox
                        endpoint="/api/v1/policies"
                        :model-value="policyFilter === NO_POLICY ? '' : policyFilter"
                        :initial-label="labels.policy"
                        :placeholder="t('snapshots.allPolicies')"
                        allow-clear
                        class="w-full sm:w-44"
                        @update:model-value="onPolicyPicked"
                    />
                    <AsyncCombobox
                        endpoint="/api/v1/destinations"
                        :model-value="destinationFilter"
                        :initial-label="labels.destination"
                        :placeholder="t('snapshots.allDestinations')"
                        allow-clear
                        class="w-full sm:w-48"
                        @update:model-value="onDestinationPicked"
                    />
                    <Button variant="outline" :aria-pressed="pinnedOnly" data-testid="filter-pinned"
                        :class="cn('col-span-2 justify-self-start', pinnedOnly && 'border-primary bg-primary/10 dark:bg-primary/20')"
                        @click="pinnedOnly = !pinnedOnly">
                        <Pin class="size-4" aria-hidden="true" />
                        {{ t('pin.filter') }}
                    </Button>
                </div>
                <span v-if="!loading && (view === 'list' || groups.length > 0)" class="text-sm text-muted-foreground" data-testid="snapshots-summary">
                    <template v-if="view === 'list'">{{ t('snapshots.count', total, { named: { n: formatCount(total) } }) }}</template>
                    <template v-else>
                        {{ t('snapshots.count', groupedTotal, { named: { n: formatCount(groupedTotal) } }) }}
                        <span aria-hidden="true">&middot;</span>
                        {{ t('snapshotGroups.hosts', groupedHosts, { named: { n: formatCount(groupedHosts) } }) }}
                        <span aria-hidden="true">&middot;</span>
                        {{ t('snapshotGroups.added', { size: formatBytes(groupedSize) }) }}
                    </template>
                </span>
                <div role="group" :aria-label="t('snapshotGroups.viewLabel')"
                    class="inline-flex self-start rounded-lg border bg-muted/50 p-0.5 sm:ml-auto sm:self-auto">
                    <Button v-for="v in ([
                        { id: 'grouped', icon: Layers, label: t('snapshotGroups.viewGrouped') },
                        { id: 'list', icon: List, label: t('snapshotGroups.viewList') },
                    ] as const)" :key="v.id" variant="ghost" size="sm" :aria-pressed="view === v.id"
                        :data-testid="`view-${v.id}`"
                        :class="cn('h-7 rounded-md px-2.5 text-muted-foreground hover:bg-transparent hover:text-foreground',
                            view === v.id && 'bg-background text-foreground shadow-xs hover:bg-background dark:bg-input/40 dark:hover:bg-input/40')"
                        @click="view = v.id">
                        <component :is="v.icon" class="size-4" aria-hidden="true" />
                        {{ v.label }}
                    </Button>
                </div>
            </div>

            <!-- Filters a picker cannot show: a host, and snapshots of no policy -->
            <div v-if="hostFilter || policyFilter === NO_POLICY" class="flex flex-wrap items-center gap-2">
                <Badge v-if="policyFilter === NO_POLICY" variant="secondary" class="h-7 gap-1 pr-1 pl-2.5 text-xs font-normal">
                    {{ t('snapshotGroups.noPolicy') }}
                    <button type="button" class="rounded-sm p-0.5 hover:bg-foreground/10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                        :aria-label="t('snapshotGroups.removeFilter', { name: t('snapshotGroups.noPolicy') })"
                        data-testid="clear-no-policy" @click="policyFilter = ''">
                        <X class="size-3.5" aria-hidden="true" />
                    </button>
                </Badge>
                <Badge v-if="hostFilter" variant="secondary" class="h-7 gap-1 pr-1 pl-2.5 text-xs font-normal">
                    {{ t('snapshotGroups.hostFilter', { host: hostFilter }) }}
                    <button type="button" class="rounded-sm p-0.5 hover:bg-foreground/10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                        :aria-label="t('snapshotGroups.removeFilter', { name: hostFilter })"
                        data-testid="clear-host" @click="hostFilter = ''">
                        <X class="size-3.5" aria-hidden="true" />
                    </button>
                </Badge>
            </div>
        </div>

        <!-- Bulk delete of the checked snapshots -->
        <BulkSummary v-if="view === 'list' && bulkSummary" :summary="bulkSummary" @dismiss="bulkSummary = null" />
        <BulkActionBar v-if="view === 'list'" :count="selectedCount" :busy="bulkBusy" @clear="clearSelection">
            <Button size="sm" variant="destructive" :disabled="bulkBusy" data-testid="bulk-delete" @click="bulkDeleteOpen = true">
                <Trash2 class="w-4 h-4" />
                {{ t('common.delete') }}
            </Button>
        </BulkActionBar>

        <!-- Grouped by policy and host -->
        <div v-if="view === 'grouped'" class="flex flex-col gap-4" data-testid="snapshot-groups">
            <template v-if="loading">
                <div v-for="n in 2" :key="n" class="overflow-hidden rounded-lg border bg-card">
                    <div class="border-b bg-muted/30 px-4 py-3"><Skeleton class="h-4 w-40" /></div>
                    <div v-for="m in 2" :key="m" class="flex items-center gap-4 px-4 py-4">
                        <Skeleton class="size-8 rounded-md" />
                        <Skeleton class="h-4 w-32" />
                        <Skeleton class="ml-auto hidden h-6 w-40 md:block" />
                        <Skeleton class="h-4 w-16" />
                    </div>
                </div>
            </template>

            <div v-else-if="groups.length === 0" class="rounded-lg border border-dashed">
                <EmptyState :icon="hasFilters ? SearchX : Camera"
                    :title="hasFilters ? t('snapshotGroups.noMatch') : t('snapshots.empty')"
                    :description="hasFilters ? t('snapshotGroups.noMatchDetail') : t('snapshots.emptyDetail')">
                    <Button v-if="hasFilters" variant="outline" size="sm" @click="clearFilters">
                        {{ t('snapshotGroups.clearFilters') }}
                    </Button>
                </EmptyState>
            </div>

            <template v-else>
                <!-- One set of column names for every card; the rows carry them for screen readers -->
                <div aria-hidden="true"
                    class="-mb-2 hidden grid-cols-[1rem_minmax(0,1fr)_minmax(9rem,14rem)_5.5rem_5.5rem_7.5rem] gap-x-5 px-[calc(1rem+1px)] text-xs font-medium text-muted-foreground md:grid">
                    <span />
                    <span>{{ t('snapshotList.colHost') }}</span>
                    <span>{{ t('snapshotGroups.colTimeline', { days: TIMELINE_DAYS }) }}</span>
                    <span class="text-right">{{ t('snapshotGroups.colCount') }}</span>
                    <span class="text-right">{{ t('snapshots.colAdded') }}</span>
                    <span class="text-right">{{ t('snapshotGroups.colLast') }}</span>
                </div>
                <section v-for="p in policyGroups" :key="p.key" :aria-labelledby="`snapshot-policy-${p.key}`"
                    class="overflow-hidden rounded-lg border bg-card shadow-xs" data-testid="snapshot-policy-group">
                    <header class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b bg-muted/40 px-4 py-2.5 dark:bg-muted/20">
                        <h2 :id="`snapshot-policy-${p.key}`" class="flex min-w-0 items-center gap-2 text-sm font-semibold">
                            <RouterLink v-if="p.policyId && !p.policyDeleted" :to="{ name: 'policy-detail', params: { id: p.policyId } }"
                                class="truncate underline-offset-4 hover:underline">
                                {{ p.policyName }}
                            </RouterLink>
                            <span v-else-if="p.policyId" class="truncate">{{ p.policyName || t('snapshotGroups.deletedPolicy') }}</span>
                            <span v-else class="truncate">{{ t('snapshotGroups.noPolicy') }}</span>
                            <Badge v-if="p.policyDeleted" variant="outline" class="font-normal">{{ t('snapshots.deleted') }}</Badge>
                        </h2>
                        <p class="text-xs text-muted-foreground sm:ml-auto">
                            {{ t('snapshotGroups.hosts', p.hosts.length, { named: { n: formatCount(p.hosts.length) } }) }}
                            <span aria-hidden="true">&middot;</span>
                            {{ t('snapshots.count', p.count, { named: { n: formatCount(p.count) } }) }}
                            <span aria-hidden="true">&middot;</span>
                            {{ formatBytes(p.sizeBytes) }}
                        </p>
                        <p v-if="!p.policyId" class="w-full text-xs text-muted-foreground">{{ t('snapshotGroups.noPolicyHelp') }}</p>
                    </header>
                    <ul class="divide-y">
                        <li v-for="g in p.hosts" :key="g.hostname">
                            <SnapshotGroupRow :group="g" :timeline-from="timelineFrom" :destination-id="destinationFilter || undefined" :pinned-only="pinnedOnly"
                                :is-admin="authStore.isAdmin" :refresh-key="refreshKey"
                                @details="openDetailsSheet" @restore="openRestoreSheet" @delete="openDeleteDialog" />
                        </li>
                    </ul>
                </section>
            </template>
        </div>

        <!-- One row per snapshot: a table, or cards on a phone -->
        <ResponsiveList v-else :items="snapshots" :columns="columns" :loading="loading" :label="t('snapshots.title')"
            :selection="authStore.isAdmin ? selection : undefined" :select-name="(s) => abbreviate(s.restic_snapshot_id)">
            <template #policy="{ item: snapshot }">
                <div class="font-medium">{{ snapshot.policy_name || t('snapshotGroups.noPolicy') }}</div>
                <div v-if="snapshot.hostname || snapshot.agent_name" class="text-xs font-normal text-muted-foreground">{{ snapshot.hostname || snapshot.agent_name }}</div>
            </template>
            <template #destination="{ item: snapshot }">
                <div class="flex items-center gap-2">
                    <span>{{ snapshot.destination_name }}</span>
                    <Badge v-if="snapshot.destination_deleted" variant="outline"
                        :title="t('snapshots.deletedTitle')">
                        {{ t('snapshots.deleted') }}
                    </Badge>
                    <Badge v-if="snapshot.unusual && !snapshot.unusual.accepted_at" variant="warning">{{ t('unusual.badge') }}</Badge>
                    <PinBadge :snapshot="snapshot" />
                </div>
            </template>
            <template #snapshotId="{ item: snapshot }">
                <span v-if="snapshot.destination_deleted" class="font-mono text-sm"
                    :title="t('snapshots.browseUnavailableTitle')">
                    {{ abbreviate(snapshot.restic_snapshot_id) }}
                </span>
                <span v-else-if="!authStore.isAdmin" class="font-mono text-sm">
                    {{ abbreviate(snapshot.restic_snapshot_id) }}
                </span>
                <RouterLink v-else :to="{ name: 'snapshot-browse', params: { id: snapshot.id } }"
                    class="font-mono text-sm underline-offset-4 hover:underline"
                    :title="t('snapshots.browseTitle', { id: snapshot.restic_snapshot_id })">
                    {{ abbreviate(snapshot.restic_snapshot_id) }}
                </RouterLink>
            </template>
            <template #size="{ item: snapshot }">
                {{ snapshot.summary ? formatBytes(snapshot.summary.total_bytes_processed) : EMPTY_VALUE }}
            </template>
            <template #added="{ item: snapshot }">
                {{ formatBytes(snapshot.size_bytes) }}
            </template>
            <template #created="{ item: snapshot }">
                <TimeAgo :value="snapshot.created_at" />
            </template>
            <!-- Details for everyone, restore and delete for admins -->
            <template #actions="{ item: snapshot }">
                <DropdownMenu>
                    <DropdownMenuTrigger as-child>
                        <Button variant="ghost" size="icon" class="w-8 h-8">
                            <MoreHorizontal class="w-4 h-4" />
                            <span class="sr-only">{{ t('snapshots.openActions') }}</span>
                        </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem @click="openDetailsSheet(snapshot)">
                            <Info class="w-4 h-4 mr-2" />
                            {{ t('snapshots.details') }}
                        </DropdownMenuItem>
                        <template v-if="authStore.isAdmin">
                            <DropdownMenuItem v-if="!snapshot.destination_deleted"
                                @click="router.push({ name: 'snapshot-compare', params: { id: snapshot.id } })">
                                <GitCompareArrows class="w-4 h-4 mr-2" />
                                {{ t('snapshots.compare') }}
                            </DropdownMenuItem>
                            <DropdownMenuItem v-if="!snapshot.destination_deleted && !snapshot.pin" @click="openDetailsSheet(snapshot)">
                                <Pin class="w-4 h-4 mr-2" />
                                {{ t('pin.pin') }}
                            </DropdownMenuItem>
                            <DropdownMenuItem @click="openRestoreSheet(snapshot)">
                                <RotateCcw class="w-4 h-4 mr-2" />
                                {{ t('snapshots.restore') }}
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem class="text-destructive focus:text-destructive"
                                @click="openDeleteDialog(snapshot)">
                                <Trash2 class="w-4 h-4 mr-2" />
                                {{ t('common.delete') }}
                            </DropdownMenuItem>
                        </template>
                    </DropdownMenuContent>
                </DropdownMenu>
            </template>
            <template #empty>
                <EmptyState :icon="hasFilters ? SearchX : Camera"
                    :title="hasFilters ? t('snapshotGroups.noMatch') : t('snapshots.empty')"
                    :description="hasFilters ? t('snapshotGroups.noMatchDetail') : t('snapshots.emptyDetail')">
                    <Button v-if="hasFilters" variant="outline" size="sm" @click="clearFilters">
                        {{ t('snapshotGroups.clearFilters') }}
                    </Button>
                </EmptyState>
            </template>
        </ResponsiveList>

        <!-- Pagination -->
        <div v-if="view === 'list' && !loading && totalPages > 1" class="flex items-center justify-between text-sm text-muted-foreground">
            <span>
                {{ t('snapshots.showing', {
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

    <!-- Details sheet -->
    <SnapshotDetailsSheet :open="detailsSheetOpen" :snapshot="detailsSnapshot" @update:open="detailsSheetOpen = $event"
        @changed="(s) => { detailsSnapshot = s; refresh({ quiet: true }) }" />

    <!-- Restore sheet -->
    <RestoreSheet :open="restoreSheetOpen" :snapshot="restoreSnapshot" @update:open="restoreSheetOpen = $event" />

    <!-- Bulk delete confirmation -->
    <AlertDialog :open="bulkDeleteOpen" @update:open="bulkDeleteOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('snapshots.bulkDeleteTitle', selectedCount, { named: { n: selectedCount } }) }}</AlertDialogTitle>
                <AlertDialogDescription>{{ t('snapshots.bulkDeleteBody') }}</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel>{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction variant="destructive" data-testid="confirm-bulk-delete" @click="confirmBulkDelete">
                    {{ t('common.delete') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>

    <!-- Delete confirmation dialog -->
    <AlertDialog :open="deleteDialogOpen" @update:open="deleteDialogOpen = $event">
        <AlertDialogContent>
            <AlertDialogHeader>
                <AlertDialogTitle>{{ t('snapshots.deleteTitle') }}</AlertDialogTitle>
                <AlertDialogDescription>
                    <span v-if="snapshotToDelete">
                        {{ t('snapshots.deleteBody', { id: abbreviate(snapshotToDelete.restic_snapshot_id) }) }}
                    </span>
                </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
                <AlertDialogCancel :disabled="deleteLoading">{{ t('common.cancel') }}</AlertDialogCancel>
                <AlertDialogAction variant="destructive"
                    :disabled="deleteLoading" @click="confirmDelete">
                    {{ deleteLoading ? t('snapshots.deleting') : t('common.delete') }}
                </AlertDialogAction>
            </AlertDialogFooter>
        </AlertDialogContent>
    </AlertDialog>
</template>