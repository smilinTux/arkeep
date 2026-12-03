<script setup lang="ts">
/**
 * RestorePreviewSummary shows what a restore would do, from its dry run: a
 * bar of the files per action, one tile per action with its count and size,
 * and the sampled files, filterable by action.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatBytes, formatCount } from '@/lib/format'
import { RESTORE_ACTIONS, previewBytes, previewFiles, previewTotal } from '@/lib/restore'
import { baseName, parentDir } from '@/lib/snapshotTree'
import type { RestoreAction, RestorePreview } from '@/types'

const props = defineProps<{
    preview: RestorePreview
}>()

const { t } = useI18n()

// Each action takes a status colour (lib/status): new files are good news,
// overwritten ones need a look, deleted ones are destructive. Tailwind needs
// whole class names.
const SOLID: Record<RestoreAction, string> = {
    restored: 'bg-status-healthy-solid',
    updated: 'bg-status-warning-solid',
    unchanged: 'bg-status-idle-solid',
    deleted: 'bg-status-failing-solid',
}

const total = computed(() => previewTotal(props.preview))

// segments are the actions with files, as shares of the bar. A share has a
// floor so that one deleted file among thousands still shows.
const segments = computed(() =>
    RESTORE_ACTIONS
        .map((action) => ({ action, n: previewFiles(props.preview, action) }))
        .filter((s) => s.n > 0)
        .map((s) => ({ ...s, width: Math.max(2, (s.n / total.value) * 100) })),
)

const barLabel = computed(() =>
    RESTORE_ACTIONS
        .map((a) => t(`restoreSheet.preview.counts.${a}`, { n: formatCount(previewFiles(props.preview, a)) }, previewFiles(props.preview, a)))
        .join(', '),
)

// filter is the action whose files are listed; the first one with files.
const filter = ref<RestoreAction>('restored')
watch(
    () => props.preview,
    (p) => {
        filter.value = RESTORE_ACTIONS.find((a) => a !== 'unchanged' && previewFiles(p, a) > 0)
            ?? RESTORE_ACTIONS.find((a) => previewFiles(p, a) > 0)
            ?? 'restored'
    },
    { immediate: true },
)

const listed = computed(() => props.preview.items.filter((i) => i.action === filter.value))
const more = computed(() => previewFiles(props.preview, filter.value) - listed.value.length)
</script>

<template>
    <div class="flex flex-col gap-4" data-testid="restore-preview">
        <p v-if="total === 0" class="rounded-md border border-dashed p-4 text-sm text-muted-foreground">
            {{ t('restoreSheet.preview.nothing') }}
        </p>

        <template v-else>
            <div class="flex h-2.5 w-full gap-0.5 overflow-hidden rounded-full bg-muted" role="img" :aria-label="barLabel">
                <div v-for="s in segments" :key="s.action" :class="['h-full first:rounded-l-full last:rounded-r-full', SOLID[s.action]]"
                    :style="{ width: `${s.width}%` }" />
            </div>

            <dl class="grid grid-cols-2 gap-2 sm:grid-cols-4">
                <div v-for="a in RESTORE_ACTIONS" :key="a" class="rounded-md border bg-card px-3 py-2"
                    :data-action="a" :class="{ 'opacity-60': previewFiles(preview, a) === 0 }">
                    <dt class="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <span :class="['size-2 shrink-0 rounded-full', SOLID[a]]" aria-hidden="true" />
                        {{ t(`restoreSheet.preview.actions.${a}`) }}
                    </dt>
                    <dd class="mt-0.5 text-lg font-semibold tabular-nums leading-tight">
                        {{ formatCount(previewFiles(preview, a)) }}
                    </dd>
                    <dd class="text-xs text-muted-foreground tabular-nums">
                        {{ previewFiles(preview, a) > 0 && a !== 'deleted' ? formatBytes(previewBytes(preview, a)) : ' ' }}
                    </dd>
                </div>
            </dl>

            <div class="flex flex-col gap-2">
                <div class="flex flex-wrap gap-1.5" role="group" :aria-label="t('restoreSheet.preview.filterLabel')">
                    <button v-for="a in RESTORE_ACTIONS.filter((x) => previewFiles(preview, x) > 0)" :key="a" type="button"
                        class="inline-flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs transition-colors focus-visible:ring-ring/50 focus-visible:ring-[3px] outline-none hover:bg-accent aria-pressed:border-primary aria-pressed:bg-primary/10 aria-pressed:text-foreground text-muted-foreground"
                        :aria-pressed="filter === a" @click="filter = a">
                        <span :class="['size-2 rounded-full', SOLID[a]]" aria-hidden="true" />
                        {{ t(`restoreSheet.preview.actions.${a}`) }}
                        <span class="tabular-nums">{{ formatCount(previewFiles(preview, a)) }}</span>
                    </button>
                </div>

                <ul class="max-h-60 divide-y overflow-y-auto rounded-md border bg-card text-sm" :aria-label="t(`restoreSheet.preview.actions.${filter}`)">
                    <li v-for="item in listed" :key="item.path" class="flex items-center gap-3 px-3 py-1.5" :title="item.path">
                        <span class="min-w-0 flex-1">
                            <span class="block truncate">{{ baseName(item.path) }}</span>
                            <span class="block truncate text-xs text-muted-foreground">{{ parentDir(item.path) }}</span>
                        </span>
                        <span v-if="item.action !== 'deleted'" class="shrink-0 text-xs text-muted-foreground tabular-nums">{{ formatBytes(item.size) }}</span>
                    </li>
                    <li v-if="more > 0" class="px-3 py-1.5 text-xs text-muted-foreground">
                        {{ t('restoreSheet.preview.more', { n: formatCount(more) }, more) }}
                    </li>
                </ul>
            </div>
        </template>

        <ul v-if="preview.warnings.length" class="flex flex-col gap-1 rounded-md border border-status-warning/40 bg-status-warning-soft p-3 text-xs text-status-warning">
            <li v-for="w in preview.warnings" :key="w">{{ w }}</li>
        </ul>
    </div>
</template>
