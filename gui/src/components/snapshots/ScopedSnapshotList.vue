<script setup lang="ts">
/**
 * ScopedSnapshotList is the Snapshots tab of a detail page: the restore points
 * of one destination or one policy, newest first, with their details and
 * (admins) browse and restore. Older ones load on demand; the Snapshots page
 * has the full list with every filter.
 */
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Archive, ArrowRight, Info, Loader2, RotateCcw } from '@lucide/vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import SectionCard from '@/components/shared/SectionCard.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import PinBadge from '@/components/snapshots/PinBadge.vue'
import SnapshotDetailsSheet from '@/components/snapshots/SnapshotDetailsSheet.vue'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { formatBytes, formatCount } from '@/lib/format'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Snapshot } from '@/types'

const PAGE_SIZE = 20

const props = defineProps<{
    /** Whose snapshots: a destination's or a policy's. */
    scope: 'destination' | 'policy'
    id: string
}>()

// The column that tells the rows apart: the policy on a destination, the
// destination on a policy.
const queryKey = computed(() => (props.scope === 'destination' ? 'destination_id' : 'policy_id'))
const listQuery = computed(() => ({ [queryKey.value]: props.id }))
const url = (limit: number, offset: number) =>
    `/api/v1/snapshots?${queryKey.value}=${props.id}&limit=${limit}&offset=${offset}`

const { t } = useI18n()
const authStore = useAuthStore()

const snapshots = ref<Snapshot[]>([])
const total = ref(0)
const loading = ref(true)
const loadingMore = ref(false)
const error = ref<string | null>(null)

const detailsOpen = ref(false)
const restoreOpen = ref(false)
const selected = ref<Snapshot | null>(null)

const beginRequest = requestOrder()

// fetchSnapshots loads the first page again, as many rows as are shown, so a
// live refresh keeps what "Show more" opened.
async function fetchSnapshots({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) loading.value = true
    try {
        const limit = Math.min(Math.max(snapshots.value.length, PAGE_SIZE), 100)
        const res = await api<ApiResponse<{ items: Snapshot[]; total: number }>>(
            url(limit, 0))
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

async function loadMore() {
    loadingMore.value = true
    try {
        const res = await api<ApiResponse<{ items: Snapshot[]; total: number }>>(
            url(PAGE_SIZE, snapshots.value.length))
        const known = new Set(snapshots.value.map((s) => s.id))
        snapshots.value = [...snapshots.value, ...res.data.items.filter((s) => !known.has(s.id))]
        total.value = res.data.total
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('snapshots.loadFailed'))
    } finally {
        loadingMore.value = false
    }
}

function openDetails(s: Snapshot) {
    selected.value = s
    detailsOpen.value = true
}

function openRestore(s: Snapshot) {
    selected.value = s
    restoreOpen.value = true
}

onMounted(() => fetchSnapshots())
useLiveRefresh('snapshots', fetchSnapshots)
</script>

<template>
    <SectionCard :title="t('snapshotList.title')"
        :description="loading ? undefined : t(`snapshotList.description.${scope}`, total, { named: { n: formatCount(total) } })"
        body-class="px-0 sm:px-0 pb-0 pt-3 gap-0">
        <template #actions>
            <Button variant="ghost" size="sm" as-child class="-mr-2">
                <RouterLink :to="{ name: 'snapshots', query: listQuery }">
                    {{ t('snapshotList.openList') }}
                    <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                </RouterLink>
            </Button>
        </template>

        <Alert v-if="error" variant="destructive" class="mx-5 mb-3 w-auto">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead class="pl-5">{{ t('snapshots.colCreated') }}</TableHead>
                    <TableHead>{{ scope === 'destination' ? t('snapshots.colPolicy') : t('snapshots.colDestination') }}</TableHead>
                    <TableHead class="hidden md:table-cell">{{ t('snapshotList.colHost') }}</TableHead>
                    <TableHead class="hidden lg:table-cell">{{ t('snapshots.colSnapshotId') }}</TableHead>
                    <TableHead class="hidden sm:table-cell text-right" :title="t('snapshots.colAddedTitle')">{{ t('snapshots.colAdded') }}</TableHead>
                    <TableHead class="pr-5"><span class="sr-only">{{ t('snapshots.openActions') }}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                <template v-if="loading">
                    <TableRow v-for="n in 4" :key="n">
                        <TableCell class="pl-5"><Skeleton class="h-4 w-20" /></TableCell>
                        <TableCell><Skeleton class="h-4 w-28" /></TableCell>
                        <TableCell class="hidden md:table-cell"><Skeleton class="h-4 w-20" /></TableCell>
                        <TableCell class="hidden lg:table-cell"><Skeleton class="h-4 w-16" /></TableCell>
                        <TableCell class="hidden sm:table-cell"><Skeleton class="ml-auto h-4 w-14" /></TableCell>
                        <TableCell class="pr-5" />
                    </TableRow>
                </template>
                <TableRow v-else-if="snapshots.length === 0">
                    <TableCell colspan="6">
                        <div class="flex flex-col items-center gap-3 py-12 text-center">
                            <div class="rounded-full bg-muted p-3"><Archive class="w-6 h-6 text-muted-foreground" aria-hidden="true" /></div>
                            <div>
                                <p class="text-sm font-medium">{{ t('snapshots.empty') }}</p>
                                <p class="mt-1 text-xs text-muted-foreground">{{ t('snapshots.emptyDetail') }}</p>
                            </div>
                        </div>
                    </TableCell>
                </TableRow>
                <template v-else>
                    <TableRow v-for="s in snapshots" :key="s.id" data-testid="snapshot-row">
                        <TableCell class="pl-5 text-sm"><TimeAgo :value="s.created_at" /></TableCell>
                        <TableCell class="max-w-48">
                            <div class="flex min-w-0 items-center gap-2">
                                <span class="truncate text-sm font-medium">{{ scope === 'destination' ? (s.policy_name || s.hostname) : s.destination_name }}</span>
                                <Badge v-if="s.is_imported" variant="outline">{{ t('snapshotBrowse.imported') }}</Badge>
                                <Badge v-if="s.unusual && !s.unusual.accepted_at" variant="warning">{{ t('unusual.badge') }}</Badge>
                                <PinBadge :snapshot="s" />
                            </div>
                        </TableCell>
                        <TableCell class="hidden md:table-cell text-sm text-muted-foreground">{{ s.hostname || s.agent_name }}</TableCell>
                        <TableCell class="hidden lg:table-cell">
                            <RouterLink v-if="authStore.isAdmin" :to="{ name: 'snapshot-browse', params: { id: s.id } }"
                                class="font-mono text-xs underline-offset-4 hover:underline"
                                :title="t('snapshots.browseTitle', { id: s.restic_snapshot_id })">
                                {{ s.restic_snapshot_id.slice(0, 8) }}
                            </RouterLink>
                            <span v-else class="font-mono text-xs">{{ s.restic_snapshot_id.slice(0, 8) }}</span>
                        </TableCell>
                        <TableCell class="hidden sm:table-cell text-right text-sm tabular-nums text-muted-foreground">
                            {{ formatBytes(s.size_bytes) }}
                        </TableCell>
                        <TableCell class="pr-5">
                            <div class="flex justify-end gap-1">
                                <Button variant="ghost" size="icon" class="size-8"
                                    :aria-label="t('snapshots.details')" :title="t('snapshots.details')" @click="openDetails(s)">
                                    <Info class="w-4 h-4" />
                                </Button>
                                <Button v-if="authStore.isAdmin" variant="ghost" size="icon" class="size-8"
                                    :aria-label="t('snapshots.restore')" :title="t('snapshots.restore')" @click="openRestore(s)">
                                    <RotateCcw class="w-4 h-4" />
                                </Button>
                            </div>
                        </TableCell>
                    </TableRow>
                </template>
            </TableBody>
        </Table>

        <div v-if="!loading && snapshots.length < total" class="flex justify-center border-t px-5 py-3">
            <Button variant="outline" size="sm" :disabled="loadingMore" data-testid="snapshots-more" @click="loadMore">
                <Loader2 v-if="loadingMore" class="w-4 h-4 mr-1.5 motion-safe:animate-spin" />
                {{ t('snapshotList.showMore', { shown: formatCount(snapshots.length), total: formatCount(total) }) }}
            </Button>
        </div>
    </SectionCard>

    <SnapshotDetailsSheet :open="detailsOpen" :snapshot="selected" @update:open="detailsOpen = $event"
        @changed="(s) => { selected = s; fetchSnapshots({ quiet: true }) }" />
    <RestoreSheet v-if="authStore.isAdmin" :open="restoreOpen" :snapshot="selected" @update:open="restoreOpen = $event" />
</template>
