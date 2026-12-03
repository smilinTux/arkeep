<script setup lang="ts">
/**
 * SpaceGrowthChart draws the repository size over time as an area, and its
 * projection as a dashed line in the same colour that continues from the
 * newest size. One series with a forecast, so the legend is two words under
 * the chart rather than a box.
 */
import { computed, useTemplateRef } from 'vue'
import { useElementSize } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { VisArea, VisAxis, VisLine, VisXYContainer } from '@unovis/vue'
import { ChartContainer, ChartCrosshair, ChartTooltip, ChartTooltipContent, componentToString, type ChartConfig } from '@/components/ui/chart'
import { formatBytes, formatShortDate } from '@/lib/format'
import { growthPoints, type GrowthPoint } from '@/lib/space'
import type { SizeSample, SpaceGrowth } from '@/types'

const props = defineProps<{
    history: SizeSample[]
    current: number
    growth: SpaceGrowth | null
    horizonDays: number
}>()

const { t } = useI18n()

const config = {
    stored: { get label() { return t('space.chartStored') }, color: 'var(--chart-1)' },
    projected: { get label() { return t('space.chartProjected') }, color: 'var(--chart-1)' },
} satisfies ChartConfig

const points = computed(() => growthPoints(props.history, props.current, props.growth, props.horizonDays))
const actual = computed(() => points.value.filter(p => p.stored !== undefined))
const projection = computed(() => points.value.filter(p => p.projected !== undefined))

const x = (d: GrowthPoint) => d.t
const yStored = (d: GrowthPoint) => d.stored
const yProjected = (d: GrowthPoint) => d.projected

// Evenly spaced date labels, as many as fit (one per 80 px, up to five).
const box = useTemplateRef<HTMLElement>('box')
const { width } = useElementSize(box)
const xTicks = computed(() => {
    const pts = points.value
    if (pts.length < 2) return pts.map(p => p.t)
    const first = pts[0]!.t
    const last = pts[pts.length - 1]!.t
    const n = width.value > 0 ? Math.min(5, Math.max(2, Math.floor(width.value / 80))) : 5
    return Array.from({ length: n }, (_, i) => first + ((last - first) * i) / (n - 1))
})

const ariaLabel = computed(() => {
    const a = actual.value
    if (!a.length) return t('space.growthChartEmpty')
    const end = projection.value[projection.value.length - 1]
    return t('space.growthChartSummary', {
        from: formatBytes(a[0]!.stored), to: formatBytes(a[a.length - 1]!.stored),
        projected: end ? formatBytes(end.projected) : formatBytes(a[a.length - 1]!.stored),
        n: props.horizonDays,
    })
})

const tooltip = componentToString(config, ChartTooltipContent, {
    config,
    labelFormatter: (v: number | Date) => formatShortDate(new Date(v)),
    valueFormatter: (v: number) => formatBytes(v),
})
// Only the series of the hovered point, not the t key.
const template = (d: GrowthPoint, xv: number | Date) => {
    const payload: Record<string, number> = {}
    if (d.stored !== undefined) payload.stored = d.stored
    else if (d.projected !== undefined) payload.projected = d.projected
    return tooltip?.(payload, xv) ?? ''
}
</script>

<template>
    <div class="flex flex-col gap-2">
        <div ref="box" class="h-48" role="img" :aria-label="ariaLabel">
            <ChartContainer :config="config" :cursor="true">
                <!-- No container data: it would replace each mark's own data, and
                     the area would run on to the projection's end at zero. -->
                <VisXYContainer :y-domain-min-constraint="[0, 0]">
                    <VisArea :data="actual" :x="x" :y="yStored" color="var(--color-stored)" :opacity="0.25" :line="true" />
                    <VisLine :data="projection" :x="x" :y="yProjected" color="var(--color-projected)"
                        :line-width="2" :line-dash-array="[5, 5]" />
                    <VisAxis type="x" :tick-values="xTicks" :tick-format="(v: number) => formatShortDate(new Date(v))"
                        :grid-line="false" />
                    <VisAxis type="y" :num-ticks="4" :tick-format="(v: number) => formatBytes(v)" />
                    <ChartTooltip />
                    <ChartCrosshair :data="points" :x="x" :y="[yStored, yProjected]" :template="template" color="var(--color-stored)" />
                </VisXYContainer>
            </ChartContainer>
        </div>
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-hidden="true">
            <span class="inline-flex items-center gap-1.5">
                <span class="h-0.5 w-4 rounded-full bg-chart-1" />{{ t('space.chartStored') }}
            </span>
            <span v-if="projection.length" class="inline-flex items-center gap-1.5">
                <span class="w-4 border-t-2 border-dashed border-chart-1" />{{ t('space.chartProjected') }}
            </span>
        </div>
    </div>
</template>
