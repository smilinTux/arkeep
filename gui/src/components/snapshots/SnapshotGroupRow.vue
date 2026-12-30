<script setup lang="ts">
/**
 * SnapshotGroupRow is one host of a policy on the grouped Snapshots page: how
 * many snapshots, what they added, when the last one was made and a timeline
 * of the last days. Opening it loads the newest snapshots of the group with
 * their actions; the full set is one link away in the list view.
 */
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, ChevronRight, GitCompareArrows, Info, MoreHorizontal, Pin, RotateCcw, Server, Trash2 } from '@lucide/vue'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import PinBadge from '@/components/snapshots/PinBadge.vue'
import SnapshotTimeline from '@/components/snapshots/SnapshotTimeline.vue'
import { requestOrder } from '@/lib/requestOrder'
import { formatBytes, formatCount, formatDateTime } from '@/lib/format'
import { groupListQuery, NO_POLICY, type SnapshotGroup } from '@/lib/snapshotGroups'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Snapshot } from '@/types'

/** Snapshots shown in an open group; the rest are in the list view. */
const SHOWN = 10

const props = defineProps<{
    group: SnapshotGroup
    timelineFrom: Date
    /** The destination filter of the page, if any. */
    destinationId?: string
    /** Only the pinned snapshots, as the page counts them. */
    pinnedOnly?: boolean
    isAdmin: boolean
    /** Changes when the page reloads, so an open group reloads too. */
    refreshKey: number
}>()

const emit = defineEmits<{
    (e: 'details', snapshot: Snapshot): void
    (e: 'restore', snapshot: Snapshot): void
    (e: 'delete', snapshot: Snapshot): void
}>()

const { t } = useI18n()

const open = ref(false)
const snapshots = ref<Snapshot[]>([])
const loaded = ref(false)
const error = ref<string | null>(null)
const beginRequest = requestOrder()

const listQuery = computed(() => {
    const query = groupListQuery(props.group)
    if (props.destinationId) query.destination_id = props.destinationId
    if (props.pinnedOnly) query.pinned = 'true'
    return query
})

async function load() {
    const request = beginRequest()
    try {
        const params = new URLSearchParams({
            policy_id: props.group.policy_id ?? NO_POLICY,
            hostname: props.group.hostname,
            limit: String(SHOWN),
            offset: '0',
        })
        if (props.destinationId) params.set('destination_id', props.destinationId)
        if (props.pinnedOnly) params.set('pinned', 'true')
        const res = await api<ApiResponse<{ items: Snapshot[]; total: number }>>(`/api/v1/snapshots?${params}`)
        if (!request.show()) return
        snapshots.value = res.data.items
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('snapshots.loadFailed'))
    } finally {
        loaded.value = true
    }
}

watch(open, (isOpen) => {
    if (isOpen) void load()
})

// Reload an open group when the page reloads or the group changes.
watch(() => [props.refreshKey, props.group.count, props.group.last_at], () => {
    if (open.value) void load()
})
</script>

<template>
    <Collapsible v-model:open="open" data-testid="snapshot-group">
        <CollapsibleTrigger
            class="group/row grid w-full grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-2 px-4 py-3 text-left transition-colors hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring data-[state=open]:bg-muted/30 md:grid-cols-[1rem_minmax(0,1fr)_minmax(9rem,14rem)_5.5rem_5.5rem_7.5rem] md:gap-x-5">
            <ChevronRight class="size-4 text-muted-foreground transition-transform motion-reduce:transition-none group-data-[state=open]/row:rotate-90" aria-hidden="true" />
            <span class="flex min-w-0 items-center gap-2.5">
                <span class="hidden size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground sm:flex" aria-hidden="true">
                    <Server class="size-4" />
                </span>
                <span class="min-w-0">
                    <span class="block truncate text-sm font-medium" data-testid="group-host">{{ group.hostname || t('snapshotGroups.unknownHost') }}</span>
                    <span class="block truncate text-xs text-muted-foreground md:hidden">
                        {{ t('snapshots.count', group.count, { named: { n: formatCount(group.count) } }) }}
                        <span aria-hidden="true">&middot;</span>
                        {{ formatBytes(group.size_bytes) }}
                    </span>
                    <span class="hidden truncate text-xs text-muted-foreground md:block">
                        {{ t('snapshotGroups.since', { date: formatDateTime(group.first_at) }) }}
                    </span>
                </span>
            </span>
            <span class="text-right text-xs text-muted-foreground md:order-last md:text-sm">
                <span class="sr-only">{{ t('snapshotGroups.colLast') }}: </span>
                <TimeAgo :value="group.last_at" />
            </span>
            <SnapshotTimeline :timeline="group.timeline" :from="timelineFrom"
                class="col-span-2 col-start-2 md:col-span-1 md:col-start-auto" />
            <span class="hidden text-right text-sm tabular-nums md:block" data-testid="group-count">
                <span class="sr-only">{{ t('snapshotGroups.colCount') }}: </span>{{ formatCount(group.count) }}
            </span>
            <span class="hidden text-right text-sm tabular-nums text-muted-foreground md:block">
                <span class="sr-only">{{ t('snapshots.colAdded') }}: </span>{{ formatBytes(group.size_bytes) }}
            </span>
        </CollapsibleTrigger>

        <CollapsibleContent>
            <div class="border-t bg-muted/20 dark:bg-muted/10" data-testid="group-snapshots">
                <p v-if="error" class="px-4 py-3 text-sm text-destructive md:pl-13">{{ error }}</p>
                <div v-else-if="!loaded" class="space-y-2 px-4 py-3 md:pl-13">
                    <Skeleton v-for="n in Math.min(group.count, 3)" :key="n" class="h-5 w-full" />
                </div>
                <ul v-else class="divide-y divide-border/60">
                    <li v-for="s in snapshots" :key="s.id" data-testid="group-snapshot"
                        class="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-4 py-1.5 md:grid-cols-[minmax(0,10rem)_minmax(0,1fr)_6rem_5.5rem_2rem] md:gap-x-5 md:pl-13">
                        <span class="min-w-0 text-sm">
                            <TimeAgo :value="s.created_at" />
                            <Badge v-if="s.unusual && !s.unusual.accepted_at" variant="warning" class="ml-2">{{ t('unusual.badge') }}</Badge>
                            <PinBadge :snapshot="s" class="ml-2" />
                            <span class="block truncate text-xs text-muted-foreground md:hidden">
                                {{ s.destination_name }}
                                <span aria-hidden="true">&middot;</span>
                                {{ formatBytes(s.size_bytes) }}
                            </span>
                        </span>
                        <span class="hidden min-w-0 items-center gap-2 text-sm text-muted-foreground md:flex">
                            <span class="truncate">{{ s.destination_name }}</span>
                            <Badge v-if="s.destination_deleted" variant="outline" :title="t('snapshots.deletedTitle')">
                                {{ t('snapshots.deleted') }}
                            </Badge>
                        </span>
                        <span class="hidden md:block">
                            <RouterLink v-if="isAdmin && !s.destination_deleted"
                                :to="{ name: 'snapshot-browse', params: { id: s.id } }"
                                class="font-mono text-xs underline-offset-4 hover:underline"
                                :title="t('snapshots.browseTitle', { id: s.restic_snapshot_id })">
                                {{ s.restic_snapshot_id.slice(0, 8) }}
                            </RouterLink>
                            <span v-else class="font-mono text-xs">{{ s.restic_snapshot_id.slice(0, 8) }}</span>
                        </span>
                        <span class="hidden text-right text-sm tabular-nums text-muted-foreground md:block">
                            {{ formatBytes(s.size_bytes) }}
                        </span>
                        <DropdownMenu>
                            <DropdownMenuTrigger as-child>
                                <Button variant="ghost" size="icon" class="size-8 justify-self-end">
                                    <MoreHorizontal class="size-4" />
                                    <span class="sr-only">{{ t('snapshots.openActions') }}</span>
                                </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                                <DropdownMenuItem @click="emit('details', s)">
                                    <Info class="mr-2 size-4" />
                                    {{ t('snapshots.details') }}
                                </DropdownMenuItem>
                                <template v-if="isAdmin">
                                    <DropdownMenuItem v-if="!s.destination_deleted" as-child>
                                        <RouterLink :to="{ name: 'snapshot-compare', params: { id: s.id } }">
                                            <GitCompareArrows class="mr-2 size-4" />
                                            {{ t('snapshots.compare') }}
                                        </RouterLink>
                                    </DropdownMenuItem>
                                    <DropdownMenuItem v-if="!s.destination_deleted && !s.pin" @click="emit('details', s)">
                                        <Pin class="mr-2 size-4" />
                                        {{ t('pin.pin') }}
                                    </DropdownMenuItem>
                                    <DropdownMenuItem @click="emit('restore', s)">
                                        <RotateCcw class="mr-2 size-4" />
                                        {{ t('snapshots.restore') }}
                                    </DropdownMenuItem>
                                    <DropdownMenuSeparator />
                                    <DropdownMenuItem class="text-destructive focus:text-destructive" @click="emit('delete', s)">
                                        <Trash2 class="mr-2 size-4" />
                                        {{ t('common.delete') }}
                                    </DropdownMenuItem>
                                </template>
                            </DropdownMenuContent>
                        </DropdownMenu>
                    </li>
                </ul>
                <div v-if="loaded && !error && group.count > snapshots.length"
                    class="flex items-center gap-2 border-t border-border/60 px-4 py-2 md:pl-13">
                    <RouterLink :to="{ name: 'snapshots', query: listQuery }" data-testid="group-show-all"
                        class="inline-flex items-center gap-1 rounded-sm text-sm font-medium text-primary-text underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
                        {{ t('snapshotGroups.showAll', { n: formatCount(group.count) }) }}
                        <ArrowRight class="size-4" aria-hidden="true" />
                    </RouterLink>
                </div>
            </div>
        </CollapsibleContent>
    </Collapsible>
</template>
