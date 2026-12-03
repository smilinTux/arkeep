<script setup lang="ts">
/**
 * SpaceAddedChart shows what backups added to storage each day, after
 * deduplication and compression. The tooltip adds the size before
 * compression and the number of snapshots.
 */
import { computed, useTemplateRef } from 'vue'
import { useElementSize } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { VisAxis, VisGroupedBar, VisXYContainer } from '@unovis/vue'
import { ChartContainer, ChartCrosshair, ChartTooltip, ChartTooltipContent, componentToString, type ChartConfig } from '@/components/ui/chart'
import { formatBytes, formatCount, formatShortDate } from '@/lib/format'
import type { SpaceDay } from '@/types'

const props = defineProps<{ days: SpaceDay[] }>()
const { t } = useI18n()

const config = {
    packed: { get label() { return t('space.addedPacked') }, color: 'var(--chart-2)' },
    raw: { get label() { return t('space.addedRaw') } },
    snapshots: { get label() { return t('space.addedSnapshots') } },
} satisfies ChartConfig

const x = (_d: SpaceDay, i: number) => i
const y = (d: SpaceDay) => d.data_added_packed

// As many date labels as fit (one per 72 px, up to six), always including
// the last day.
const box = useTemplateRef<HTMLElement>('box')
const { width } = useElementSize(box)
const xTicks = computed(() => {
    const n = props.days.length
    if (n === 0) return []
    const fit = width.value > 0 ? Math.max(2, Math.floor(width.value / 72)) : 6
    const step = Math.max(1, Math.ceil(n / Math.min(6, fit)))
    const ticks: number[] = []
    for (let i = n - 1; i >= 0; i -= step) ticks.unshift(i)
    return ticks
})

const ariaLabel = computed(() => {
    const total = props.days.reduce((s, d) => s + d.data_added_packed, 0)
    const snaps = props.days.reduce((s, d) => s + d.snapshots, 0)
    return t('space.addedChartSummary', { size: formatBytes(total), n: props.days.length, count: snaps })
})

const tooltip = componentToString(config, ChartTooltipContent, {
    config,
    labelFormatter: (i: number | Date) => formatShortDate(props.days[i as number]?.day ?? ''),
    valueFormatter: (v: unknown) => (typeof v === 'string' ? v : formatBytes(v as number)),
})
const template = (d: SpaceDay, xv: number | Date) =>
    tooltip?.({ packed: d.data_added_packed, raw: d.data_added, snapshots: formatCount(d.snapshots) }, xv) ?? ''
</script>

<template>
    <div ref="box" class="h-40" role="img" :aria-label="ariaLabel">
        <ChartContainer :config="config" :cursor="true">
            <VisXYContainer :data="days" :y-domain-min-constraint="[0, 0]">
                <VisGroupedBar :x="x" :y="[y]" color="var(--color-packed)" :rounded-corners="2" :bar-min-height="0" />
                <VisAxis type="x" :tick-values="xTicks" :grid-line="false"
                    :tick-format="(v: number) => formatShortDate(days[Math.round(v)]?.day ?? '')" />
                <VisAxis type="y" :num-ticks="3" :tick-format="(v: number) => formatBytes(v)" />
                <ChartTooltip />
                <ChartCrosshair :template="template" color="var(--color-packed)" />
            </VisXYContainer>
        </ChartContainer>
    </div>
</template>
