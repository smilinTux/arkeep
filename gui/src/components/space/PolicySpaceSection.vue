<script setup lang="ts">
/**
 * PolicySpaceSection is the storage view of a policy: the size of what it
 * backs up, what its snapshots store across its destinations, how much
 * deduplication and compression save, what its backups add over time, and
 * how that splits between destinations.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { EMPTY_VALUE, formatBytes } from '@/lib/format'
import { requestOrder } from '@/lib/requestOrder'
import { formatPercent, formatRatio, savedFraction } from '@/lib/space'
import { api } from '@/services/api'
import type { ApiResponse, PolicySpace } from '@/types'
import SpaceAddedChart from './SpaceAddedChart.vue'
import SpaceShareTable from './SpaceShareTable.vue'
import SpaceStat from './SpaceStat.vue'
import SpaceWindowPicker from './SpaceWindowPicker.vue'

const props = defineProps<{ policyId: string }>()
const { t } = useI18n()

const days = ref(90)
const data = ref<PolicySpace | null>(null)
const loading = ref(true)
const failed = ref(false)
const beginRequest = requestOrder()

async function fetchSpace({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) loading.value = true
    try {
        const res = await api<ApiResponse<PolicySpace>>(`/api/v1/policies/${props.policyId}/space?days=${days.value}`)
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

watch(() => [props.policyId, days.value], () => fetchSpace(), { immediate: true })
useLiveRefresh('snapshots', fetchSpace)

// The newest snapshot over all destinations: the current size of the source.
const latest = computed(() => {
    let best: { at: string, bytes: number } | null = null
    for (const d of data.value?.destinations ?? []) {
        if (d.latest_at && (!best || d.latest_at > best.at)) best = { at: d.latest_at, bytes: d.latest_logical_bytes }
    }
    return best
})
const saved = computed(() => data.value ? savedFraction(data.value.logical_bytes, data.value.data_added_packed) : null)
const backupsInWindow = computed(() => data.value?.backups.length ?? 0)
const averageAdded = computed(() => {
    const b = data.value?.backups.filter(x => x.has_summary) ?? []
    return b.length ? b.reduce((s, x) => s + x.data_added_packed, 0) / b.length : null
})
</script>

<template>
    <section class="flex flex-col gap-4 rounded-md border p-4" data-testid="policy-space" :aria-labelledby="`space-${policyId}`">
        <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 :id="`space-${policyId}`" class="text-sm font-semibold">{{ t('space.title') }}</h2>
            <SpaceWindowPicker v-model="days" />
        </div>

        <div v-if="loading && !data" class="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <Skeleton v-for="n in 4" :key="n" class="h-24" />
        </div>
        <Alert v-else-if="failed && !data" variant="destructive">
            <AlertDescription>{{ t('space.loadError') }}</AlertDescription>
        </Alert>

        <p v-else-if="data && data.snapshot_count === 0" class="py-6 text-center text-sm text-muted-foreground">
            {{ t('space.noSnapshots') }}
        </p>

        <template v-else-if="data">
            <div class="grid grid-cols-1 gap-3 min-[420px]:grid-cols-2 lg:grid-cols-4">
                <SpaceStat :label="t('space.sourceSize')" :value="latest ? formatBytes(latest.bytes) : EMPTY_VALUE">
                    <i18n-t v-if="latest" keypath="space.sourceSizeHint" scope="global">
                        <template #when><TimeAgo :value="latest.at" /></template>
                    </i18n-t>
                </SpaceStat>
                <SpaceStat :label="t('space.storedByPolicy')" :value="formatBytes(data.data_added_packed)">
                    {{ t('space.storedByPolicyHint', data.destinations.length, { named: { n: data.destinations.length } }) }}
                </SpaceStat>
                <SpaceStat :label="t('space.saved')" :value="saved === null ? EMPTY_VALUE : formatPercent(saved)"
                    :aside="data.dedup_ratio ? formatRatio(data.dedup_ratio) : undefined">
                    {{ t('space.savedPolicyHint', { logical: formatBytes(data.logical_bytes) }) }}
                </SpaceStat>
                <SpaceStat :label="t('space.perBackup')" :value="averageAdded === null ? EMPTY_VALUE : formatBytes(averageAdded)"
                    :aside="data.compression_ratio ? t('space.compressedBy', { ratio: formatRatio(data.compression_ratio) }) : undefined">
                    {{ t('space.perBackupHint', backupsInWindow, { named: { n: backupsInWindow } }) }}
                </SpaceStat>
            </div>

            <p v-if="data.summary_count < data.snapshot_count" class="text-xs text-muted-foreground" data-testid="space-partial">
                {{ t('space.partialSummary', { n: data.summary_count, total: data.snapshot_count }) }}
            </p>

            <div class="flex flex-col gap-3">
                <div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                    <h3 class="text-sm font-medium">{{ t('space.addedTitle') }}</h3>
                    <p v-if="data.growth" class="text-sm text-muted-foreground tabular-nums" data-testid="space-rate">
                        {{ t('space.policyGrowth', { size: formatBytes(data.growth.bytes_per_day), month: formatBytes(data.growth.bytes_per_day * 30) }) }}
                    </p>
                </div>
                <SpaceAddedChart :days="data.added_by_day" />
            </div>

            <div v-if="data.destinations.length" class="flex flex-col gap-2">
                <h3 class="text-sm font-medium">{{ t('space.byDestination') }}</h3>
                <SpaceShareTable :shares="data.destinations" kind="destination" />
            </div>
        </template>
    </section>
</template>
