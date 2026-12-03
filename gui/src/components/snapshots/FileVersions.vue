<script setup lang="ts">
/**
 * FileVersions shows the history of one file across the snapshots of its
 * series (the same policy on the same destination): a timeline of its
 * versions, oldest to newest, where snapshots that hold the same file collapse
 * into one point, and the details of the chosen version with its restore and
 * download actions.
 *
 * The timeline is a horizontal listbox: arrow keys, Home and End move the
 * choice, and each point reads as a sentence.
 */
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArchiveRestore, Download, History, RefreshCw } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { formatBytes, formatCount, formatDateTime, formatShortDate, formatTime } from '@/lib/format'
import { groupOf, groupVersions, newestOf, type VersionChange, type VersionGroup } from '@/lib/fileVersions'
import { baseName, parentDir } from '@/lib/snapshotTree'
import { cn } from '@/lib/utils'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, FileVersionsResponse, Snapshot } from '@/types'

const props = defineProps<{
    open: boolean
    // snapshot is the snapshot being browsed; its series is searched.
    snapshot: Snapshot | null
    path: string
    // agentId reads the repository, as for browsing.
    agentId: string
}>()

const emit = defineEmits<{
    'update:open': [value: boolean]
    // restore asks the page to restore path from that snapshot.
    restore: [snapshotId: string]
}>()

const { t } = useI18n()

const data = ref<FileVersionsResponse | null>(null)
const loading = ref(false)
const error = ref<string | null>(null)
const downloadError = ref<string | null>(null)
const selectedKey = ref<string | null>(null)

const groups = computed(() => groupVersions(data.value?.items ?? []))
const versionCount = computed(() => groups.value.filter((g) => g.present).length)
const selected = computed(() => groups.value.find((g) => g.key === selectedKey.value) ?? null)
const name = computed(() => baseName(props.path))

// requestKey changes whenever the answer would.
const requestKey = computed(() =>
    props.open && props.snapshot && props.path && props.agentId
        ? `${props.snapshot.id}|${props.path}|${props.agentId}`
        : null,
)

let seq = 0
async function load() {
    const s = props.snapshot
    if (!s || !requestKey.value) return
    const mine = ++seq
    loading.value = true
    error.value = null
    downloadError.value = null
    try {
        const params = new URLSearchParams({ path: props.path, agent_id: props.agentId })
        const res = await api<ApiResponse<FileVersionsResponse>>(`/api/v1/snapshots/${s.id}/versions?${params}`)
        if (mine !== seq) return
        data.value = res.data
        selectedKey.value = groupOf(groups.value, s.id)?.key ?? null
        loading.value = false
        // Focus the chosen point, so the arrow keys move along the timeline.
        const at = groups.value.findIndex((g) => g.key === selectedKey.value)
        if (at >= 0) void choose(at)
    } catch (e: unknown) {
        if (mine !== seq) return
        data.value = null
        error.value = apiErrorMessage(e, t('fileVersions.loadFailed'))
    } finally {
        if (mine === seq) loading.value = false
    }
}

watch(requestKey, (key, old) => {
    if (key && key !== old) {
        data.value = null
        void load()
    }
}, { immediate: true })

// ── Timeline ──────────────────────────────────────────────────────────────

const DOT: Record<VersionChange, string> = {
    added: 'border-status-healthy-solid bg-status-healthy-solid text-white',
    changed: 'border-primary bg-primary text-primary-foreground',
    deleted: 'border-dashed border-status-failing bg-background text-status-failing',
}
const BADGE: Record<VersionChange, 'healthy' | 'warning' | 'failing'> = {
    added: 'healthy',
    changed: 'warning',
    deleted: 'failing',
}

function when(g: VersionGroup): string {
    return g.snapshots[0]!.created_at
}

function pointLabel(g: VersionGroup): string {
    const parts = [formatDateTime(when(g)), t(`fileVersions.change.${g.change}`)]
    if (g.present) parts.push(formatBytes(g.size))
    parts.push(t('fileVersions.snapshotCount', { n: formatCount(g.snapshots.length) }, g.snapshots.length))
    return parts.join(', ')
}

const options = ref<HTMLElement[]>([])

async function choose(index: number, focus = true) {
    const g = groups.value[index]
    if (!g) return
    selectedKey.value = g.key
    downloadError.value = null
    await nextTick()
    const el = options.value[index]
    if (focus) el?.focus()
    el?.scrollIntoView?.({ block: 'nearest', inline: 'center' })
}

function onKeydown(ev: KeyboardEvent) {
    const i = groups.value.findIndex((g) => g.key === selectedKey.value)
    const last = groups.value.length - 1
    const next = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: last }[ev.key]
    if (next === undefined) return
    ev.preventDefault()
    void choose(Math.min(Math.max(next, 0), last))
}

// ── The chosen version ────────────────────────────────────────────────────

const versionNumber = computed(() => {
    const g = selected.value
    return g ? groups.value.filter((x) => x.present).indexOf(g) + 1 : 0
})

// shown lists the snapshots of the chosen version, the newest first, capped.
const SHOWN = 5
const shown = computed(() => [...(selected.value?.snapshots ?? [])].reverse().slice(0, SHOWN))

function deltaText(delta: number | null): string {
    if (delta === null || delta === 0) return ''
    return `${delta > 0 ? '+' : '-'}${formatBytes(Math.abs(delta))}`
}

async function download(g: VersionGroup) {
    downloadError.value = null
    try {
        const res = await api<ApiResponse<{ url: string }>>(`/api/v1/snapshots/${newestOf(g).snapshot_id}/download`, {
            method: 'POST',
            body: { path: props.path, type: 'file', agent_id: props.agentId },
        })
        const a = document.createElement('a')
        a.href = res.data.url
        a.download = ''
        a.click()
    } catch (e: unknown) {
        downloadError.value = apiErrorMessage(e, t('fileVersions.downloadFailed'))
    }
}
</script>

<template>
    <Sheet :open="props.open" @update:open="emit('update:open', $event)">
        <SheetContent class="flex w-full flex-col gap-0 sm:max-w-xl">
            <SheetHeader class="gap-1 border-b pb-4">
                <SheetTitle class="flex min-w-0 items-center gap-2">
                    <History class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span class="truncate">{{ t('fileVersions.title', { name }) }}</span>
                </SheetTitle>
                <SheetDescription class="truncate" :title="path">
                    {{ t('fileVersions.subtitle', { folder: parentDir(path), destination: snapshot?.destination_name ?? '' }) }}
                </SheetDescription>
            </SheetHeader>

            <div class="flex flex-1 flex-col gap-5 overflow-y-auto px-4 py-5" data-testid="file-versions">
                <!-- Loading -->
                <div v-if="loading" class="flex flex-col gap-4" aria-busy="true">
                    <p class="text-sm text-muted-foreground">
                        {{ snapshot?.policy_name
                            ? t('fileVersions.searchingPolicy', { policy: snapshot.policy_name })
                            : t('fileVersions.searching') }}
                    </p>
                    <div class="flex items-start justify-between gap-2 px-2">
                        <div v-for="n in 4" :key="n" class="flex flex-col items-center gap-2">
                            <Skeleton class="size-6 rounded-full" />
                            <Skeleton class="h-3 w-12" />
                        </div>
                    </div>
                    <Skeleton class="h-40 w-full" />
                </div>

                <!-- Error -->
                <div v-else-if="error" class="flex flex-col items-start gap-3">
                    <Alert variant="destructive">
                        <AlertDescription>{{ error }}</AlertDescription>
                    </Alert>
                    <Button variant="outline" size="sm" @click="load">
                        <RefreshCw class="size-4" aria-hidden="true" />
                        {{ t('fileVersions.retry') }}
                    </Button>
                </div>

                <p v-else-if="data && groups.length === 0"
                    class="rounded-md border border-dashed p-6 text-center text-sm text-muted-foreground">
                    {{ t('fileVersions.none') }}
                </p>

                <template v-else-if="data">
                    <div class="flex flex-col gap-1">
                        <p class="text-sm">
                            <span class="font-medium">{{ t('fileVersions.versions', { n: formatCount(versionCount) }, versionCount) }}</span>{{ ' '
                            }}<span class="text-muted-foreground">{{ t('fileVersions.inSnapshots', { n: formatCount(data.items.length) }, data.items.length) }}</span>
                        </p>
                        <p v-if="data.total > data.items.length" class="text-xs text-muted-foreground">
                            {{ t('fileVersions.truncated', { n: formatCount(data.items.length), total: formatCount(data.total) }) }}
                        </p>
                    </div>

                    <!-- Timeline, oldest to newest -->
                    <div class="-mx-4 -my-1.5 overflow-x-auto px-4 py-1.5">
                        <div role="listbox" aria-orientation="horizontal" :aria-label="t('fileVersions.timelineLabel', { name })"
                            class="flex min-w-max" @keydown="onKeydown">
                            <div v-for="(g, i) in groups" :key="g.key" :ref="(el) => { if (el) options[i] = el as HTMLElement }"
                                role="option" :aria-selected="g.key === selectedKey" :aria-label="pointLabel(g)"
                                :tabindex="g.key === selectedKey ? 0 : -1" :data-change="g.change"
                                class="group relative flex min-w-24 flex-1 cursor-pointer flex-col items-center gap-1 rounded-lg px-1 pb-1 text-center outline-none select-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                                @click="choose(i)">
                                <!-- The line through the points -->
                                <span v-if="groups.length > 1" aria-hidden="true"
                                    :class="cn('absolute top-3 h-0.5 bg-border', i === 0 ? 'left-1/2 right-0' : i === groups.length - 1 ? 'left-0 right-1/2' : 'inset-x-0')" />
                                <span aria-hidden="true"
                                    :class="cn('relative z-10 flex size-6 items-center justify-center rounded-full border-2 text-[10px] font-semibold tabular-nums motion-safe:transition-shadow',
                                        DOT[g.change],
                                        g.key === selectedKey ? 'ring-4 ring-ring/40' : 'group-hover:ring-4 group-hover:ring-ring/15')">
                                    {{ g.snapshots.length > 1 ? g.snapshots.length : '' }}
                                </span>
                                <span aria-hidden="true" class="mt-1 text-xs tabular-nums"
                                    :class="g.key === selectedKey ? 'font-semibold' : 'font-medium'">{{ formatShortDate(when(g)) }}</span>
                                <span aria-hidden="true" class="text-[11px] leading-tight text-muted-foreground tabular-nums">{{ formatTime(when(g)) }}</span>
                                <span aria-hidden="true" class="text-[11px] leading-tight tabular-nums"
                                    :class="g.present ? 'text-muted-foreground' : 'text-status-failing'">
                                    {{ g.present ? formatBytes(g.size) : t('fileVersions.change.deleted') }}
                                </span>
                            </div>
                        </div>
                    </div>

                    <!-- The chosen version -->
                    <section v-if="selected" class="rounded-lg border bg-card shadow-xs" aria-live="polite"
                        :aria-label="t('fileVersions.detailLabel')" data-testid="version-detail">
                        <div class="flex items-start justify-between gap-3 border-b px-4 py-3">
                            <div class="min-w-0">
                                <h3 class="text-sm font-semibold">
                                    {{ selected.present
                                        ? t('fileVersions.versionOf', { n: versionNumber, total: versionCount })
                                        : t('fileVersions.deletedTitle') }}
                                </h3>
                                <p class="text-xs text-muted-foreground">
                                    {{ selected.snapshots.length > 1
                                        ? t('fileVersions.range', { from: formatDateTime(when(selected)), to: formatDateTime(newestOf(selected).created_at) })
                                        : formatDateTime(when(selected)) }}
                                </p>
                            </div>
                            <Badge :variant="BADGE[selected.change]">{{ t(`fileVersions.change.${selected.change}`) }}</Badge>
                        </div>

                        <dl v-if="selected.present" class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 px-4 py-3 text-sm">
                            <dt class="text-muted-foreground">{{ t('fileVersions.size') }}</dt>
                            <dd class="tabular-nums">
                                {{ formatBytes(selected.size) }}
                                <span v-if="deltaText(selected.delta)" class="ml-1.5 text-xs text-muted-foreground">
                                    {{ t('fileVersions.delta', { delta: deltaText(selected.delta) }) }}
                                </span>
                            </dd>
                            <dt class="text-muted-foreground">{{ t('fileVersions.modified') }}</dt>
                            <dd class="tabular-nums">{{ selected.mtime ? formatDateTime(selected.mtime) : '' }}</dd>
                        </dl>
                        <p v-else class="px-4 py-3 text-sm text-muted-foreground">{{ t('fileVersions.deletedBody') }}</p>

                        <div class="border-t px-4 py-3">
                            <p class="mb-1.5 text-xs font-medium text-muted-foreground">
                                {{ t('fileVersions.snapshots', { n: formatCount(selected.snapshots.length) }, selected.snapshots.length) }}
                            </p>
                            <ul class="flex flex-col gap-1 text-sm">
                                <li v-for="s in shown" :key="s.snapshot_id" class="flex items-center gap-2">
                                    <RouterLink :to="{ name: 'snapshot-browse', params: { id: s.snapshot_id }, query: { path: parentDir(path) } }"
                                        class="font-mono text-xs underline-offset-4 hover:underline focus-visible:underline">
                                        {{ s.restic_snapshot_id.slice(0, 8) }}
                                    </RouterLink>
                                    <span class="text-muted-foreground tabular-nums">{{ formatDateTime(s.created_at) }}</span>
                                    <Badge v-if="s.snapshot_id === snapshot?.id" variant="outline" class="ml-auto">
                                        {{ t('fileVersions.thisSnapshot') }}
                                    </Badge>
                                </li>
                                <li v-if="selected.snapshots.length > SHOWN" class="text-xs text-muted-foreground">
                                    {{ t('fileVersions.moreSnapshots', { n: formatCount(selected.snapshots.length - SHOWN) }, selected.snapshots.length - SHOWN) }}
                                </li>
                            </ul>
                        </div>

                        <div v-if="selected.present" class="flex flex-wrap gap-2 border-t px-4 py-3">
                            <Button size="sm" @click="emit('restore', newestOf(selected).snapshot_id)">
                                <ArchiveRestore class="size-4" aria-hidden="true" />
                                {{ t('fileVersions.restore') }}
                            </Button>
                            <Button v-if="selected.type === 'file'" size="sm" variant="outline" @click="download(selected)">
                                <Download class="size-4" aria-hidden="true" />
                                {{ t('fileVersions.download') }}
                            </Button>
                        </div>
                    </section>

                    <Alert v-if="downloadError" variant="destructive">
                        <AlertDescription>{{ downloadError }}</AlertDescription>
                    </Alert>
                </template>
            </div>
        </SheetContent>
    </Sheet>
</template>
