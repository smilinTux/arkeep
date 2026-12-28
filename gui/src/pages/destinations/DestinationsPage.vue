<script setup lang="ts">
import { ref, onMounted, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import { Button } from '@/components/ui/button'
import {
  Plus,
  MoreHorizontal,
  PencilLine,
  Copy,
  Trash2,
  Archive,
  HardDrive,
  Server,
  Globe,
  Network,
  Cloud,
  Power,
  PowerOff,
  Wrench,
  Play,
  ShieldCheck,
  ChevronDown,
} from '@lucide/vue'
import { EMPTY_VALUE, formatBytes, formatDateTime } from '@/lib/format'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { lockExplanation, lockLabel } from '@/lib/destinationLocks'
import { useListSort } from '@/composables/useListSort'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { Destination, ApiResponse } from '@/types'
import DestinationSheet from '@/components/destinations/DestinationSheet.vue'
import ImportSnapshotsDialog from '@/components/destinations/ImportSnapshotsDialog.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import BulkActionBar from '@/components/shared/BulkActionBar.vue'
import BulkSummary from '@/components/shared/BulkSummary.vue'
import { useSelection } from '@/composables/useSelection'
import { runBulk, summarize, type BulkSummaryData } from '@/lib/bulk'
import { toast } from '@/composables/useToast'
import MaintenanceBadge from '@/components/destinations/MaintenanceBadge.vue'
import DestinationDeleteDialog from '@/components/destinations/DestinationDeleteDialog.vue'

interface DestinationListResponse {
  items: Destination[]
  total: number
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const authStore = useAuthStore()
const { t, te } = useI18n()

const destinations = ref<Destination[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)

const page = ref(1)
const pageSize = 50
const offset = computed(() => (page.value - 1) * pageSize)
const totalPages = computed(() => Math.ceil(total.value / pageSize))

// How many destinations on the current page need retention reconfiguration
// after the migration backfill (issue #130). An approximation across large
// installs with more than one page of destinations, but exact for the vast
// majority — good enough for a "go look at this" nudge.
const needsReviewCount = computed(() => destinations.value.filter(d => d.retention_needs_review).length)

// Usage-column sort, applied server-side so ordering is global across pages
// and kept in the URL. Cycles: none → desc → asc → none.
const listSort = useListSort('destinations', { keys: ['usage'] })
const sortParams = listSort.queryParams

// On a phone: name (with its retention and check badges) and status on top,
// then type, usage and age.
const columns = computed<ListColumn[]>(() => [
  { key: 'name', label: t('destinations.colName'), mobile: 'title', class: 'font-medium' },
  { key: 'type', label: t('destinations.colType') },
  { key: 'status', label: t('destinations.colStatus'), mobile: 'status' },
  { key: 'usage', label: t('destinations.colUsage'), sort: 'usage', sortFirst: 'desc', class: 'text-sm tabular-nums' },
  { key: 'created', label: t('destinations.colCreated'), from: 'lg', mobileLabel: true, class: 'text-sm text-muted-foreground' },
])

// Sheet
const sheetOpen = ref(false)
const editingDestination = ref<Destination | null>(null)
// Source destination when duplicating; mutually exclusive with editingDestination.
const cloningDestination = ref<Destination | null>(null)

// Import-snapshots dialog
const importDialogOpen = ref(false)
const destinationToImport = ref<Destination | null>(null)

// Delete dialog
const deleteDialogOpen = ref(false)
const destinationToDelete = ref<Destination | null>(null)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function typeIcon(type: string) {
  switch (type) {
    case 'local': return HardDrive
    case 's3': return Cloud
    case 'sftp': return Server
    case 'rest': return Globe
    case 'rclone': return Network
    default: return HardDrive
  }
}

function typeLabel(type: string): string {
  const key = `destinations.type.${type}`
  return te(key) ? t(key) : type
}



// A new sort starts again from the first page.
watch(sortParams, () => {
  page.value = 1
  fetchDestinations()
})

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): a live
// refresh may answer after a page, sort or filter change.
const beginRequest = requestOrder()

async function fetchDestinations({ quiet = false }: FetchOptions = {}) {
  const request = beginRequest()
  if (!quiet) {
    loading.value = true
    error.value = null
  }
  try {
    const res = await api<ApiResponse<DestinationListResponse>>(`/api/v1/destinations?limit=${pageSize}&offset=${offset.value}${sortParams.value}`)
    if (!request.show()) return
    destinations.value = res.data.items
    total.value = res.data.total
    error.value = null
  } catch (e: any) {
    if (request.stale) return
    error.value = apiErrorMessage(e, t('destinations.loadFailed'))
  } finally {
    if (!quiet) loading.value = false
  }
}

// ---------------------------------------------------------------------------
// Sheet
// ---------------------------------------------------------------------------

function openCreate() {
  editingDestination.value = null
  cloningDestination.value = null
  sheetOpen.value = true
}

function openEditSheet(dest: Destination) {
  cloningDestination.value = null
  editingDestination.value = dest
  sheetOpen.value = true
}

function openCloneSheet(dest: Destination) {
  editingDestination.value = null
  cloningDestination.value = dest
  sheetOpen.value = true
}

function onSaved() {
  fetchDestinations()
}

function openImportDialog(dest: Destination) {
  destinationToImport.value = dest
  importDialogOpen.value = true
}

async function goToPage(p: number) {
  if (p < 1 || p > totalPages.value) return
  page.value = p
  await fetchDestinations()
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------

function openDeleteDialog(dest: Destination) {
  destinationToDelete.value = dest
  deleteDialogOpen.value = true
}

// onDeleted confirms the delete and refreshes the list, stepping back a page
// when the deleted destination was the last one on it. The dialog shows a
// failure itself.
async function onDeleted() {
  if (destinationToDelete.value) toast.success(t('toast.deleted', { name: destinationToDelete.value.name }))
  destinationToDelete.value = null
  if (destinations.value.length === 1 && page.value > 1) {
    page.value--
  }
  await fetchDestinations()
}

// ---------------------------------------------------------------------------
// Bulk actions (admins) on the checked destinations
// ---------------------------------------------------------------------------

const selection = useSelection(destinations)
const { count: selectedCount, keep, clear: clearSelection, selected } = selection
const bulkBusy = ref(false)
const bulkSummary = ref<BulkSummaryData | null>(null)

// bulk runs one action on every checked destination, then shows what it did
// and leaves checked the destinations it failed on.
async function bulk(action: string, run: (dest: Destination) => Promise<unknown>) {
  bulkBusy.value = true
  bulkSummary.value = null
  try {
    const result = await runBulk(selected.value, run, t('bulk.failedFallback'))
    bulkSummary.value = summarize(action, result, (d) => d.name)
    keep(result.failed.map((f) => f.item))
    await fetchDestinations({ quiet: true })
  } finally {
    bulkBusy.value = false
  }
}

function bulkSetEnabled(enabled: boolean) {
  return bulk(enabled ? t('bulk.enable') : t('bulk.disable'), (d) =>
    api(`/api/v1/destinations/${d.id}`, { method: 'PATCH', body: { enabled } }))
}

function bulkSetMaintenance(enabled: boolean) {
  return bulk(enabled ? t('repair.maintenance.start') : t('repair.maintenance.end'), (d) =>
    api(`/api/v1/destinations/${d.id}/maintenance`, { method: 'PUT', body: { enabled } }))
}

function bulkTrigger(kind: 'retention' | 'check') {
  return bulk(kind === 'retention' ? t('destinationDetail.runRetentionNow') : t('destinationDetail.runCheckNow'), (d) =>
    api(`/api/v1/destinations/${d.id}/trigger-${kind}`, { method: 'POST' }))
}

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(fetchDestinations)

// Refresh in place when a destination changes on the server, or what the list
// shows about it: the policies using it, the jobs holding it (locks).
useLiveRefresh(['destinations', 'policies', 'jobs'], fetchDestinations)
</script>

<template>
  <div class="flex flex-col gap-6 p-6">

    <!-- Header -->
    <PageHeader :title="t('destinations.title')" :description="t('destinations.subtitle')"
        :actions="[{ key: 'new-destination', label: t('destinations.newDestination'), icon: Plus, kind: 'primary', hidden: !authStore.isAdmin, onSelect: openCreate }]">
        <template #extra>
            <RefreshButton live :loading="loading" :refresh="fetchDestinations" />
        </template>
    </PageHeader>

    <!-- Error banner -->
    <Alert v-if="error" variant="destructive">
      <AlertDescription>{{ error }}</AlertDescription>
    </Alert>

    <!-- Post-upgrade retention reconfiguration banner (issue #130) — these
         destinations were shared by multiple policies with different
         retention settings before retention moved here, so it was left
         disabled rather than guessed. -->
    <Alert v-if="needsReviewCount > 0" variant="destructive">
      <AlertDescription>
        {{ t('destinations.needsReviewBanner', needsReviewCount, { named: { n: needsReviewCount } }) }}
      </AlertDescription>
    </Alert>

    <!-- Bulk actions on the checked destinations -->
    <BulkSummary v-if="bulkSummary" :summary="bulkSummary" @dismiss="bulkSummary = null" />
    <BulkActionBar :count="selectedCount" :busy="bulkBusy" @clear="clearSelection">
      <Button size="sm" variant="outline" :disabled="bulkBusy" data-testid="bulk-enable" @click="bulkSetEnabled(true)">
        <Power class="w-4 h-4" />
        {{ t('bulk.enable') }}
      </Button>
      <Button size="sm" variant="outline" :disabled="bulkBusy" data-testid="bulk-disable" @click="bulkSetEnabled(false)">
        <PowerOff class="w-4 h-4" />
        {{ t('bulk.disable') }}
      </Button>
      <!-- Less frequent actions: maintenance mode, retention and checks. -->
      <DropdownMenu>
        <DropdownMenuTrigger as-child>
          <Button size="sm" variant="outline" :disabled="bulkBusy" data-testid="bulk-more">
            {{ t('bulk.more') }}
            <ChevronDown class="w-4 h-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          <DropdownMenuItem data-testid="bulk-maintenance-start" @click="bulkSetMaintenance(true)">
            <Wrench class="w-4 h-4" />
            {{ t('repair.maintenance.start') }}
          </DropdownMenuItem>
          <DropdownMenuItem data-testid="bulk-maintenance-end" @click="bulkSetMaintenance(false)">
            <Wrench class="w-4 h-4" />
            {{ t('repair.maintenance.end') }}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem data-testid="bulk-retention" @click="bulkTrigger('retention')">
            <Play class="w-4 h-4" />
            {{ t('destinationDetail.runRetentionNow') }}
          </DropdownMenuItem>
          <DropdownMenuItem data-testid="bulk-check" @click="bulkTrigger('check')">
            <ShieldCheck class="w-4 h-4" />
            {{ t('destinationDetail.runCheckNow') }}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </BulkActionBar>

    <ResponsiveList :items="destinations" :columns="columns" :loading="loading" :sort="listSort"
      :label="t('destinations.title')" :to="(dest) => `/destinations/${dest.id}`"
      :row-label="(dest) => t('destinations.viewDestination', { name: dest.name })"
      :selection="authStore.isAdmin ? selection : undefined" :select-name="(dest) => dest.name">
      <template #name="{ item: dest }">
        <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
          {{ dest.name }}
          <Badge v-if="dest.has_repo_password" variant="outline" class="text-xs font-normal">
            {{ t('destinations.existingRepo') }}
          </Badge>
          <!-- Retention badges (issue #130), by priority: needs review
               > append-only > no retention configured. -->
          <StatusBadge v-if="dest.retention_needs_review" status="warning" class="font-normal"
            :label="t('destinations.retentionNeedsReview')" />
          <Badge v-else-if="dest.append_only" variant="outline" class="text-xs font-normal">
            {{ t('destinations.appendOnly') }}
          </Badge>
          <Badge v-else-if="!dest.retention_enabled" variant="secondary" class="text-xs font-normal">
            {{ t('destinations.noRetention') }}
          </Badge>
          <!-- Most recent integrity check failed (issue #307). -->
          <StatusBadge v-if="dest.last_check_status === 'failed'" status="failing" class="font-normal"
            :label="t('destinations.integrityCheckFailed')" />
        </div>
      </template>
      <template #type="{ item: dest }">
        <div class="flex items-center gap-2 text-sm text-muted-foreground">
          <component :is="typeIcon(dest.type)" class="w-4 h-4" />
          {{ typeLabel(dest.type) }}
        </div>
      </template>
      <template #status="{ item: dest }">
        <div class="flex items-center gap-2">
          <StatusBadge v-if="!dest.enabled" status="idle" :label="t('common.disabled')" />
          <MaintenanceBadge v-if="dest.maintenance" :maintenance="dest.maintenance" />
          <!-- Destination locks: the jobs holding the repository; links
               to the oldest one (issues #290, #319). -->
          <RouterLink v-if="dest.locks.length" :to="{ name: 'job-detail', params: { id: dest.locks[0].job_id } }"
            :title="t('destinations.inUseSince', {
              since: formatDateTime(dest.locks[0].since),
              explanation: lockExplanation(dest.locks),
            })"
            @click.stop>
            <Badge variant="outline" class="text-xs font-normal">{{ lockLabel(dest.locks) }}</Badge>
          </RouterLink>
        </div>
      </template>
      <template #usage="{ item: dest }">
        <span :class="{ 'text-muted-foreground': !(dest.repo_size_bytes > 0) }">
          {{ dest.repo_size_bytes ? formatBytes(dest.repo_size_bytes) : EMPTY_VALUE }}
        </span>
      </template>
      <template #created="{ item: dest }">
        <TimeAgo :value="dest.created_at" />
      </template>
      <!-- Every action changes the destination: admins only -->
      <template v-if="authStore.isAdmin" #actions="{ item: dest }">
        <DropdownMenu>
          <DropdownMenuTrigger as-child>
            <Button variant="ghost" size="icon" class="w-8 h-8">
              <MoreHorizontal class="w-4 h-4" />
              <span class="sr-only">{{ t('destinations.openActions') }}</span>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem @click="openEditSheet(dest)">
              <PencilLine class="w-4 h-4 mr-2" />
              {{ t('common.edit') }}
            </DropdownMenuItem>
            <DropdownMenuItem @click="openCloneSheet(dest)">
              <Copy class="w-4 h-4 mr-2" />
              {{ t('policies.duplicate') }}
            </DropdownMenuItem>
            <DropdownMenuItem @click="openImportDialog(dest)">
              <Archive class="w-4 h-4 mr-2" />
              {{ t('destinations.importSnapshots') }}
            </DropdownMenuItem>
            <DropdownMenuSeparator v-if="authStore.isAdmin" />
            <DropdownMenuItem v-if="authStore.isAdmin" class="text-destructive focus:text-destructive"
              @click="openDeleteDialog(dest)">
              <Trash2 class="w-4 h-4 mr-2" />
              {{ t('common.delete') }}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </template>
      <template #empty>
        <EmptyState :icon="HardDrive" :title="t('destinations.empty')" :description="t('destinations.emptyDetail')">
          <Button v-if="authStore.isAdmin" size="sm" @click="openCreate">
            <Plus class="w-4 h-4" />
            {{ t('destinations.newDestination') }}
          </Button>
        </EmptyState>
      </template>
    </ResponsiveList>

    <!-- Pagination -->
    <div v-if="!loading && totalPages > 1" class="flex items-center justify-between text-sm text-muted-foreground">
      <span>
        {{ t('destinations.showing', {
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

  <!-- Edit / create sheet -->
  <DestinationSheet :destination="editingDestination" :clone-from="cloningDestination" :open="sheetOpen"
    @update:open="sheetOpen = $event" @saved="onSaved" />

  <!-- Import snapshots from an existing repository into this destination -->
  <ImportSnapshotsDialog :destination="destinationToImport" :open="importDialogOpen"
    @update:open="importDialogOpen = $event" @imported="onSaved" />

  <!-- Delete confirmation dialog -->
  <DestinationDeleteDialog :open="deleteDialogOpen" :destination="destinationToDelete"
    @update:open="deleteDialogOpen = $event" @deleted="onDeleted" />
</template>