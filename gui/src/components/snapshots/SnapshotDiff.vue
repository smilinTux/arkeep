<script setup lang="ts">
/**
 * SnapshotDiff shows what changed between two snapshots: a summary of the
 * files added, removed and modified (with restic's tally of data added and
 * no longer used), then the changed files, filterable by kind and by path,
 * each with its size change and actions to see its versions or restore it.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArchiveRestore, History, Minus, PencilLine, Plus, Search } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { formatBytes, formatCount } from '@/lib/format'
import { DIFF_KINDS, countOf, filterChanges, shownSize, sizeDelta } from '@/lib/snapshotDiff'
import { baseName, parentDir } from '@/lib/snapshotTree'
import { cn } from '@/lib/utils'
import type { DiffChange, DiffKind, SnapshotDiffResponse } from '@/types'

const props = defineProps<{
    diff: SnapshotDiffResponse['diff']
    // actions shows the versions and restore buttons on each row.
    actions?: boolean
}>()

const emit = defineEmits<{
    versions: [change: DiffChange]
    restore: [change: DiffChange]
}>()

const { t } = useI18n()

// Tailwind needs whole class names.
const SOLID: Record<DiffKind, string> = {
    added: 'bg-status-healthy-solid',
    removed: 'bg-status-failing-solid',
    modified: 'bg-status-warning-solid',
}
const SOFT: Record<DiffKind, string> = {
    added: 'bg-status-healthy-soft text-status-healthy',
    removed: 'bg-status-failing-soft text-status-failing',
    modified: 'bg-status-warning-soft text-status-warning',
}
const ICON = { added: Plus, removed: Minus, modified: PencilLine }

const total = computed(() => countOf(props.diff.counts, 'all'))

// segments are the kinds with changes, as shares of the bar; a share has a
// floor so that one removed file among thousands still shows.
const segments = computed(() =>
    DIFF_KINDS
        .map((kind) => ({ kind, n: countOf(props.diff.counts, kind) }))
        .filter((s) => s.n > 0)
        .map((s) => ({ ...s, width: Math.max(2, (s.n / total.value) * 100) })),
)
const barLabel = computed(() =>
    DIFF_KINDS.map((k) => t(`snapshotDiff.counts.${k}`, { n: formatCount(countOf(props.diff.counts, k)) }, countOf(props.diff.counts, k))).join(', '),
)

function subline(kind: DiffKind): string {
    if (kind === 'added' && props.diff.added.bytes > 0) return t('snapshotDiff.newData', { size: formatBytes(props.diff.added.bytes) })
    if (kind === 'removed' && props.diff.removed.bytes > 0) return t('snapshotDiff.releasedData', { size: formatBytes(props.diff.removed.bytes) })
    return ''
}

// ── Filter and list ───────────────────────────────────────────────────────

const kind = ref<DiffKind | 'all'>('all')
const text = ref('')
const PAGE = 200
const limit = ref(PAGE)

const filtered = computed(() => filterChanges(props.diff.changes, kind.value, text.value))
const listed = computed(() => filtered.value.slice(0, limit.value))

watch([kind, text, () => props.diff], () => {
    limit.value = PAGE
})

function deltaText(c: DiffChange): string {
    const d = sizeDelta(c)
    if (c.kind !== 'modified' || d === undefined || d === 0) return ''
    return `${d > 0 ? '+' : '-'}${formatBytes(Math.abs(d))}`
}
</script>

<template>
    <div class="flex flex-col gap-4" data-testid="snapshot-diff">
        <!-- Summary -->
        <section class="flex flex-col gap-3 rounded-lg border bg-card p-4 shadow-xs" :aria-label="t('snapshotDiff.summaryLabel')">
            <dl class="grid grid-cols-3 gap-2 sm:gap-3">
                <div v-for="k in DIFF_KINDS" :key="k" :data-kind="k" class="min-w-0 rounded-md border px-3 py-2"
                    :class="{ 'opacity-60': countOf(diff.counts, k) === 0 }">
                    <dt class="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <span :class="['size-2 shrink-0 rounded-full', SOLID[k]]" aria-hidden="true" />
                        <span class="truncate">{{ t(`snapshotDiff.kinds.${k}`) }}</span>
                    </dt>
                    <dd class="mt-0.5 text-xl font-semibold leading-tight tabular-nums sm:text-2xl">{{ formatCount(countOf(diff.counts, k)) }}</dd>
                    <dd class="text-xs text-pretty text-muted-foreground tabular-nums">{{ subline(k) || '\u00a0' }}</dd>
                </div>
            </dl>
            <div v-if="total > 0" class="flex h-2 w-full gap-0.5 overflow-hidden rounded-full bg-muted" role="img" :aria-label="barLabel">
                <div v-for="s in segments" :key="s.kind" :class="['h-full first:rounded-l-full last:rounded-r-full', SOLID[s.kind]]"
                    :style="{ width: `${s.width}%` }" />
            </div>
        </section>

        <p v-if="total === 0" class="rounded-lg border border-dashed px-6 py-10 text-center text-sm text-muted-foreground">
            {{ t('snapshotDiff.none') }}
        </p>

        <section v-else class="overflow-clip rounded-lg border bg-card shadow-xs" :aria-label="t('snapshotDiff.listLabel')">
            <!-- Filters -->
            <div class="flex flex-col gap-3 border-b px-3 py-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex flex-wrap gap-1.5" role="group" :aria-label="t('snapshotDiff.kindFilter')">
                    <button v-for="k in (['all', ...DIFF_KINDS] as const)" :key="k" type="button"
                        class="inline-flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs text-muted-foreground outline-none transition-colors hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 aria-pressed:border-primary aria-pressed:bg-primary/10 aria-pressed:text-foreground disabled:opacity-50"
                        :aria-pressed="kind === k" :disabled="k !== 'all' && countOf(diff.counts, k) === 0" @click="kind = k">
                        <span v-if="k !== 'all'" :class="['size-2 rounded-full', SOLID[k]]" aria-hidden="true" />
                        {{ k === 'all' ? t('snapshotDiff.all') : t(`snapshotDiff.kinds.${k}`) }}
                        <span class="tabular-nums">{{ formatCount(countOf(diff.counts, k)) }}</span>
                    </button>
                </div>
                <div class="relative w-full sm:w-64">
                    <Search class="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
                    <Input v-model="text" type="search" class="h-9 pl-8" :placeholder="t('snapshotDiff.filterPlaceholder')"
                        :aria-label="t('snapshotDiff.filterLabel')" />
                </div>
            </div>

            <p v-if="diff.truncated" class="border-b bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                {{ t('snapshotDiff.truncated', { n: formatCount(diff.changes.length), total: formatCount(total) }) }}
            </p>

            <p v-if="filtered.length === 0" class="px-6 py-10 text-center text-sm text-muted-foreground" aria-live="polite">
                {{ t('snapshotDiff.noMatch') }}
            </p>
            <ul v-else class="divide-y" :aria-label="t('snapshotDiff.listLabel')">
                <li v-for="c in listed" :key="c.path" :data-kind="c.kind" class="flex min-h-12 items-center gap-3 px-3 py-2" :title="c.path">
                    <span :class="cn('flex size-6 shrink-0 items-center justify-center rounded-full', SOFT[c.kind])" aria-hidden="true">
                        <component :is="ICON[c.kind]" class="size-3.5" />
                    </span>
                    <div class="min-w-0 flex-1">
                        <p class="truncate text-sm" :class="c.kind === 'removed' && 'text-muted-foreground line-through decoration-status-failing/60'">
                            <span class="sr-only">{{ t(`snapshotDiff.kinds.${c.kind}`) }}: </span>{{ baseName(c.path) }}
                        </p>
                        <!-- Long folders lose their start, not the folder the file is in. -->
                        <p class="truncate text-left text-xs text-muted-foreground [direction:rtl]"><span dir="ltr">{{ parentDir(c.path) }}</span></p>
                    </div>
                    <div class="shrink-0 text-right text-xs tabular-nums">
                        <p v-if="c.kind === 'modified' && c.size_before !== undefined && c.size_after !== undefined">
                            <span class="text-muted-foreground">{{ formatBytes(c.size_before) }} &rarr; </span>{{ formatBytes(c.size_after) }}
                        </p>
                        <p v-else-if="shownSize(c) !== undefined && c.type !== 'dir'">{{ formatBytes(shownSize(c)) }}</p>
                        <p v-if="deltaText(c)" class="text-muted-foreground">{{ deltaText(c) }}</p>
                    </div>
                    <div v-if="actions" class="flex shrink-0 items-center gap-0.5">
                        <Button variant="ghost" size="icon" class="size-8" :aria-label="t('snapshotDiff.versionsAria', { name: baseName(c.path) })"
                            :title="t('snapshotDiff.versions')" @click="emit('versions', c)">
                            <History class="size-4" aria-hidden="true" />
                        </Button>
                        <Button variant="ghost" size="icon" class="size-8" :aria-label="t(`snapshotDiff.restoreAria.${c.kind === 'removed' ? 'removed' : 'other'}`, { name: baseName(c.path) })"
                            :title="t(`snapshotDiff.restore.${c.kind === 'removed' ? 'removed' : 'other'}`)" @click="emit('restore', c)">
                            <ArchiveRestore class="size-4" aria-hidden="true" />
                        </Button>
                    </div>
                </li>
            </ul>
            <div v-if="filtered.length > listed.length" class="border-t px-3 py-2">
                <Button variant="ghost" size="sm" class="w-full" @click="limit += PAGE">
                    {{ t('snapshotDiff.showMore', { n: formatCount(Math.min(PAGE, filtered.length - listed.length)), left: formatCount(filtered.length - listed.length) }) }}
                </Button>
            </div>
        </section>
    </div>
</template>
