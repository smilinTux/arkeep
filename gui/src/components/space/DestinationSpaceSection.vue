<script setup lang="ts">
/**
 * DestinationSpaceSection is the storage view of a destination: what its
 * repository takes on disk, what its snapshots would take restored, how much
 * deduplication and compression save, how the repository grows and where it
 * is heading, what each day added, and which policies use the space.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { EMPTY_VALUE, formatBytes } from '@/lib/format'
import { requestOrder } from '@/lib/requestOrder'
import { formatPercent, formatRatio, PROJECTION_DAYS, projectSize, savedFraction } from '@/lib/space'
import { api } from '@/services/api'
import type { ApiResponse, DestinationSpace } from '@/types'
import SpaceAddedChart from './SpaceAddedChart.vue'
import SpaceGrowthChart from './SpaceGrowthChart.vue'
import SpaceShareTable from './SpaceShareTable.vue'
import SpaceStat from './SpaceStat.vue'
import SpaceWindowPicker from './SpaceWindowPicker.vue'

const props = defineProps<{ destinationId: string }>()
const { t } = useI18n()

const days = ref(90)
const data = ref<DestinationSpace | null>(null)
const loading = ref(true)
const failed = ref(false)
const beginRequest = requestOrder()

async function fetchSpace({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) loading.value = true
    try {
        const res = await api<ApiResponse<DestinationSpace>>(`/api/v1/destinations/${props.destinationId}/space?days=${days.value}`)
        if (!request.show()) return
        data.value = res.data
        failed.value = false
    } catch {
        if (request.stale) return
        failed.value = true
    } finally {
        if (!quiet) loading.value = false
    }
}

watch(() => [props.destinationId, days.value], () => fetchSpace(), { immediate: true })
// A backup, a prune or a sync changes snapshots and the repository size.
useLiveRefresh((c) => c.type === 'snapshots' || (c.type === 'destinations' && (c.id === props.destinationId || c.id === '')), fetchSpace)

const saved = computed(() => data.value ? savedFraction(data.value.logical_bytes, data.value.stored_bytes) : null)
const partial = computed(() => data.value && data.value.summary_count < data.value.snapshot_count)
const projections = computed(() => PROJECTION_DAYS.map(n => ({
    n, size: data.value ? projectSize(data.value.stored_bytes, data.value.growth, n) : null,
})))
const rate = computed(() => data.value?.growth?.bytes_per_day ?? 0)
const addedInWindow = computed(() => data.value?.added_by_day.reduce((s, d) => s + d.data_added_packed, 0) ?? 0)
</script>

<template>
    <section class="flex flex-col gap-4 rounded-md border p-4" data-testid="destination-space" :aria-labelledby="`space-${destinationId}`">
        <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 :id="`space-${destinationId}`" class="text-sm font-semibold">{{ t('space.title') }}</h2>
            <SpaceWindowPicker v-model="days" />
        </div>

        <div v-if="loading && !data" class="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Skeleton v-for="n in 4" :key="n" class="h-24" />
        </div>
        <Alert v-else-if="failed && !data" variant="destructive">
            <AlertDescription>{{ t('space.loadError') }}</AlertDescription>
        </Alert>

        <template v-else-if="data">
            <div class="grid grid-cols-1 gap-3 min-[420px]:grid-cols-2 lg:grid-cols-4">
                <SpaceStat :label="t('space.stored')" :value="data.stored_updated_at ? formatBytes(data.stored_bytes) : EMPTY_VALUE">
                    <i18n-t v-if="data.stored_updated_at" keypath="space.storedHint" scope="global">
                        <template #when><TimeAgo :value="data.stored_updated_at" /></template>
                    </i18n-t>
                    <template v-else>{{ t('space.notMeasured') }}</template>
                </SpaceStat>
                <SpaceStat :label="t('space.logical')" :value="data.summary_count ? formatBytes(data.logical_bytes) : EMPTY_VALUE">
                    {{ t('space.logicalHint', data.summary_count, { named: { n: data.summary_count } }) }}
                </SpaceStat>
                <SpaceStat :label="t('space.saved')" :value="saved === null ? EMPTY_VALUE : formatPercent(saved)"
                    :aside="data.dedup_ratio ? formatRatio(data.dedup_ratio) : undefined">
                    {{ t('space.savedHint') }}
                </SpaceStat>
                <SpaceStat :label="t('space.compression')" :value="formatRatio(data.compression_ratio)">
                    {{ data.compression_ratio ? t('space.compressionHint', { raw: formatBytes(data.data_added), packed: formatBytes(data.data_added_packed) }) : t('space.compressionUnknown') }}
                </SpaceStat>
            </div>

            <p v-if="partial" class="text-xs text-muted-foreground" data-testid="space-partial">
                {{ t('space.partialSummary', { n: data.summary_count, total: data.snapshot_count }) }}
            </p>

            <div class="grid grid-cols-1 gap-4 lg:grid-cols-5">
                <div class="flex min-w-0 flex-col gap-3 lg:col-span-3">
                    <div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                        <h3 class="text-sm font-medium">{{ t('space.growthTitle') }}</h3>
                        <p v-if="data.growth" class="text-sm tabular-nums" data-testid="space-rate">
                            <span :class="rate < 0 ? 'text-status-healthy' : 'text-foreground'" class="font-medium">
                                {{ rate < 0 ? t('space.shrinkingPerDay', { size: formatBytes(-rate) }) : t('space.growingPerDay', { size: formatBytes(rate) }) }}
                            </span>
                        </p>
                    </div>
                    <SpaceGrowthChart v-if="data.size_history.length > 1 || (data.growth && data.stored_bytes)" :history="data.size_history"
                        :current="data.stored_bytes" :growth="data.growth" :horizon-days="30" />
                    <p v-else-if="data.stored_updated_at" class="rounded-md bg-muted/50 px-4 py-8 text-center text-sm text-muted-foreground"
                        data-testid="space-one-sample">
                        {{ t('space.oneSample', { size: formatBytes(data.stored_bytes) }) }}
                    </p>
                    <p v-else class="rounded-md bg-muted/50 px-4 py-8 text-center text-sm text-muted-foreground">{{ t('space.noHistory') }}</p>
                </div>
                <div class="flex flex-col gap-3 lg:col-span-2">
                    <h3 class="text-sm font-medium">{{ t('space.projection') }}</h3>
                    <dl v-if="data.growth" class="grid grid-cols-2 gap-3">
                        <div v-for="p in projections" :key="p.n" class="rounded-md bg-muted/50 p-3">
                            <dt class="text-xs text-muted-foreground">{{ t('space.inDays', { n: p.n }) }}</dt>
                            <dd class="text-lg font-semibold tabular-nums">{{ formatBytes(p.size) }}</dd>
                        </div>
                    </dl>
                    <p class="text-xs text-muted-foreground">
                        <template v-if="!data.growth">{{ t('space.growthUnknown') }}</template>
                        <template v-else-if="data.growth.method === 'history'">
                            {{ t('space.growthFromHistory', Math.max(1, Math.round(data.growth.basis_days)), { named: { n: Math.max(1, Math.round(data.growth.basis_days)) } }) }}
                        </template>
                        <template v-else>
                            {{ t('space.growthFromBackups', Math.max(1, Math.round(data.growth.basis_days)), { named: { n: Math.max(1, Math.round(data.growth.basis_days)) } }) }}
                        </template>
                    </p>
                </div>
            </div>

            <div class="flex flex-col gap-3">
                <div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                    <h3 class="text-sm font-medium">{{ t('space.addedTitle') }}</h3>
                    <p class="text-sm text-muted-foreground tabular-nums">{{ t('space.addedTotal', { size: formatBytes(addedInWindow) }) }}</p>
                </div>
                <SpaceAddedChart :days="data.added_by_day" />
            </div>

            <div v-if="data.policies.length" class="flex flex-col gap-2">
                <h3 class="text-sm font-medium">{{ t('space.byPolicy') }}</h3>
                <SpaceShareTable :shares="data.policies" kind="policy" />
            </div>
        </template>
    </section>
</template>
