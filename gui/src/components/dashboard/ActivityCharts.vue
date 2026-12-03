<script setup lang="ts">
/**
 * ActivityCharts is the dashboard's activity section: job outcomes per day,
 * the success rate and the data added per day, over 7, 14 or 30 days.
 *
 * It asks GET /api/v1/dashboard/activity for twice the range it shows, so
 * the headline can compare the success rate with the period before. Each
 * chart has a legend or headline that names its series, an empty state in
 * place of empty axes, a summary for screen readers, and one table holding
 * every value for those who cannot see the charts. The page drives it:
 * refresh() is called on load, on the refresh button and on live changes;
 * the component fetches by itself only when the range changes.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLocalStorage, usePreferredReducedMotion } from '@vueuse/core'
import { VisAxis, VisLine, VisPlotline, VisScatter, VisStackedBar, VisXYContainer } from '@unovis/vue'
import { ChartColumnBig, HardDriveUpload, Minus, RotateCw, TrendingDown, TrendingUp } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import {
    ChartContainer,
    ChartCrosshair,
    ChartTooltip,
    ChartTooltipContent,
    componentToString,
    type ChartConfig,
} from '@/components/ui/chart'
import ChartCard from './ChartCard.vue'
import ChartEmpty from './ChartEmpty.vue'
import ChartSkeleton from './ChartSkeleton.vue'
import RangeToggle from './RangeToggle.vue'
import type { FetchOptions } from '@/composables/useLiveRefresh'
import {
    DEFAULT_ACTIVITY_RANGE,
    axisTickIndexes,
    byteAxisUnit,
    isActivityRange,
    summarizeActivity,
    type ActivityRange,
    type ActivityResponse,
} from '@/lib/activity'
import { formatBytes, formatCount, formatPercent, formatShortDate } from '@/lib/format'
import { requestOrder } from '@/lib/requestOrder'
import { api } from '@/services/api'
import type { ApiResponse } from '@/types'

const { t } = useI18n()

// ── Range ────────────────────────────────────────────────────────────────────

// The range chosen last is remembered in this browser; anything else stored
// under the key (an old or hand-edited value) falls back to the default.
const storedRange = useLocalStorage<number>('arkeep:dashboard-activity-range', DEFAULT_ACTIVITY_RANGE)
const range = computed<ActivityRange>({
    get: () => (isActivityRange(storedRange.value) ? storedRange.value : DEFAULT_ACTIVITY_RANGE),
    set: (v) => { storedRange.value = v },
})

// ── Data ─────────────────────────────────────────────────────────────────────

const activity = ref<ActivityResponse | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const error = ref(false)
const beginRequest = requestOrder()

async function refresh({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    // Data on screen stays while new data loads: dimmed for a range change,
    // as it is for a live refresh.
    if (!quiet && !activity.value) loading.value = true
    else if (!quiet) refreshing.value = true
    try {
        const res = await api<ApiResponse<ActivityResponse>>(`/api/v1/dashboard/activity?days=${range.value * 2}`)
        if (!request.show()) return
        activity.value = res.data
        error.value = false
    } catch {
        if (request.stale) return
        // A quiet refresh that fails keeps what is shown; the next change retries.
        if (!quiet || !activity.value) error.value = true
    } finally {
        if (!request.stale) {
            loading.value = false
            refreshing.value = false
        }
    }
}

watch(range, () => refresh())

defineExpose({ refresh })

const summary = computed(() => (activity.value ? summarizeActivity(activity.value, range.value) : null))
const days = computed(() => summary.value?.days ?? [])
const hasJobs = computed(() => (summary.value?.current.total ?? 0) > 0)
const hasData = computed(() => (summary.value?.current.bytes ?? 0) > 0)
// Partial successes only exist with several destinations per policy: their
// series, legend entry and tooltip line show only when there are some.
const hasPartial = computed(() => (summary.value?.current.partial ?? 0) > 0)

// ── Chart data ───────────────────────────────────────────────────────────────

// Values the tooltips show are formatted here: the tooltip prints them as is.
const outcomesData = computed(() => days.value.map((d) => (hasPartial.value
    ? { succeeded: d.succeeded, partial: d.partial, failed: d.failed }
    : { succeeded: d.succeeded, failed: d.failed })))

const rateData = computed(() => days.value.map((d) => ({
    value: d.rate === null ? undefined : d.rate * 100,
    tone: d.failed > 0 ? 'failing' : d.partial > 0 ? 'warning' : 'healthy',
    rate: formatPercent(d.rate, { digits: 1 }),
    succeeded: d.succeeded,
    ...(hasPartial.value ? { partial: d.partial } : {}),
    failed: d.failed,
})))

const sizeAxis = computed(() => byteAxisUnit(Math.max(0, ...days.value.map((d) => d.bytes))))
const sizeData = computed(() => days.value.map((d) => ({
    value: d.bytes / sizeAxis.value.divisor,
    added: formatBytes(d.bytes),
})))
const averageLine = computed(() => (summary.value?.bytesPerDay ?? 0) / sizeAxis.value.divisor)

// At most 4 day labels: a third of the dashboard width fits no more without wrapping.
const ticks = computed(() => axisTickIndexes(days.value.length, 4))
const dayLabel = (i: number | Date) => {
    const d = days.value[Math.round(Number(i))]
    return d ? formatShortDate(d.date) : ''
}

// Bars get thinner, and their gaps relatively wider, as the range grows.
const barPadding = computed(() => (range.value <= 7 ? 0.35 : range.value <= 14 ? 0.3 : 0.2))

// The y axis of a count shows whole numbers only.
const countTick = (v: number | Date) => (Number.isInteger(v) ? formatCount(Number(v)) : '')
const percentTick = (v: number | Date) => formatPercent(Number(v) / 100)
const sizeTick = (v: number | Date) => `${formatCount(Number(v))} ${sizeAxis.value.unit}`

// Animate the bars and lines in, unless reduced motion is asked for.
const motion = usePreferredReducedMotion()
const duration = computed(() => (motion.value === 'reduce' ? 0 : 500))

// ── Series and tooltips ──────────────────────────────────────────────────────

// Status series use the status tokens; data added is a measure, not a status,
// so it keeps the first categorical chart colour. Labels are getters so the
// legend and tooltips follow a language change.
const outcomesConfig = {
    succeeded: { get label() { return t('dashboard.activity.succeeded') }, color: 'var(--status-healthy-solid)' },
    partial: { get label() { return t('dashboard.activity.partial') }, color: 'var(--status-warning-solid)' },
    failed: { get label() { return t('dashboard.activity.failed') }, color: 'var(--status-failing-solid)' },
} satisfies ChartConfig
// The series drawn, bottom to top, and their legend entries.
const outcomeSeries = computed(() => (hasPartial.value
    ? (['succeeded', 'partial', 'failed'] as const)
    : (['succeeded', 'failed'] as const)))
const outcomeY = computed(() => outcomeSeries.value.map((key) => (d: Record<string, number>) => d[key] ?? 0))
const outcomeColor = (_d: unknown, i: number) => outcomesConfig[outcomeSeries.value[i] ?? 'failed'].color
const outcomeLegend = computed(() => outcomeSeries.value.map((key) => ({ key, ...outcomesConfig[key] })))

// Not spread from outcomesConfig: a spread would freeze the label getters.
const rateConfig = {
    rate: { get label() { return t('dashboard.activity.successRate') }, color: 'var(--status-healthy-solid)' },
    succeeded: outcomesConfig.succeeded,
    partial: outcomesConfig.partial,
    failed: outcomesConfig.failed,
} satisfies ChartConfig
// The line only joins the points; the points carry the status of their day.
const RATE_LINE = 'color-mix(in oklch, var(--muted-foreground) 55%, transparent)'
type RatePoint = (typeof rateData.value)[number]
const pointColor = (d: RatePoint) => `var(--status-${d.tone}-solid)`

// The brand orange, softened towards the card so a row of bars is not the
// loudest thing on the page (in dark mode especially).
const SIZE_COLOR = 'color-mix(in oklch, var(--chart-1) 80%, var(--card))'
const sizeConfig = {
    added: { get label() { return t('dashboard.activity.dataAdded') }, color: SIZE_COLOR },
} satisfies ChartConfig

// componentToString must be called during setup (it calls useId internally).
const outcomesTooltip = componentToString(outcomesConfig, ChartTooltipContent, { config: outcomesConfig, labelFormatter: dayLabel })
const rateTooltip = componentToString(rateConfig, ChartTooltipContent, { config: rateConfig, labelFormatter: dayLabel })
const sizeTooltip = componentToString(sizeConfig, ChartTooltipContent, { config: sizeConfig, labelFormatter: dayLabel })

// ── Headlines and summaries ──────────────────────────────────────────────────

const rateTrend = computed(() => {
    const s = summary.value
    if (!s || s.current.rate === null) return null
    if (s.rateDelta === null) return { icon: Minus, tone: 'text-muted-foreground', text: t('dashboard.activity.rateNoPrevious', { days: range.value }) }
    const points = formatCount(Math.round(Math.abs(s.rateDelta) * 10) / 10)
    if (Math.abs(s.rateDelta) < 0.05) return { icon: Minus, tone: 'text-muted-foreground', text: t('dashboard.activity.rateSame', { days: range.value }) }
    return s.rateDelta > 0
        ? { icon: TrendingUp, tone: 'text-status-healthy', text: t('dashboard.activity.rateUp', { n: points, days: range.value }) }
        : { icon: TrendingDown, tone: 'text-status-failing', text: t('dashboard.activity.rateDown', { n: points, days: range.value }) }
})

const outcomesSummary = computed(() => t(hasPartial.value ? 'dashboard.activity.outcomesSummaryPartial' : 'dashboard.activity.outcomesSummary', {
    days: range.value,
    succeeded: formatCount(summary.value?.current.succeeded ?? 0),
    partial: formatCount(summary.value?.current.partial ?? 0),
    failed: formatCount(summary.value?.current.failed ?? 0),
}))
const rateSummary = computed(() => t('dashboard.activity.rateSummary', {
    days: range.value,
    rate: formatPercent(summary.value?.current.rate, { digits: 1 }),
}))
const sizeSummary = computed(() => t('dashboard.activity.sizeSummary', {
    days: range.value,
    size: formatBytes(summary.value?.current.bytes ?? 0),
}))
</script>

<template>
    <section class="flex flex-col gap-4" aria-labelledby="dashboard-activity-title">
        <div class="flex flex-wrap items-end justify-between gap-3">
            <div>
                <h2 id="dashboard-activity-title" class="text-base font-semibold">{{ t('dashboard.activity.title') }}</h2>
                <p class="mt-0.5 text-sm text-muted-foreground">{{ t('dashboard.activity.subtitle') }}</p>
            </div>
            <RangeToggle v-model="range" />
        </div>

        <div v-if="error" role="alert"
            class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-status-failing/25 bg-status-failing-soft px-4 py-3 text-sm text-status-failing">
            {{ t('dashboard.activity.loadFailed') }}
            <Button variant="outline" size="sm" @click="refresh()">
                <RotateCw aria-hidden="true" />
                {{ t('dashboard.activity.retry') }}
            </Button>
        </div>

        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">

            <!-- Job outcomes: stacked bars per day -->
            <ChartCard :title="t('dashboard.activity.outcomes')" :loading="loading" :refreshing="refreshing"
                class="md:col-span-2 xl:col-span-1" data-testid="chart-outcomes">
                <template #legend>
                    <ul v-if="!loading && hasJobs" class="flex items-center gap-3 text-xs text-muted-foreground">
                        <li v-for="series in outcomeLegend" :key="series.key" class="flex items-center gap-1.5">
                            <span class="size-2 rounded-[2px]" :style="{ backgroundColor: series.color }" aria-hidden="true" />
                            {{ series.label }}
                        </li>
                    </ul>
                </template>
                <template #headline>
                    <p class="flex items-baseline gap-1.5">
                        <span class="text-3xl font-semibold tracking-tight tabular-nums">{{ formatCount(summary?.current.total ?? 0) }}</span>
                        <span class="text-sm text-muted-foreground">{{ t('dashboard.activity.jobs', summary?.current.total ?? 0) }}</span>
                    </p>
                    <p v-if="hasJobs" class="flex flex-wrap gap-x-3 text-xs">
                        <span class="text-status-healthy">{{ t('dashboard.succeeded', { n: formatCount(summary?.current.succeeded ?? 0) }) }}</span>
                        <span v-if="hasPartial" class="font-medium text-status-warning">
                            {{ t('dashboard.activity.partialCount', { n: formatCount(summary?.current.partial ?? 0) }) }}
                        </span>
                        <span :class="(summary?.current.failed ?? 0) > 0 ? 'font-medium text-status-failing' : 'text-muted-foreground'">
                            {{ t('dashboard.failed', { n: formatCount(summary?.current.failed ?? 0) }) }}
                        </span>
                    </p>
                </template>
                <ChartSkeleton v-if="loading" :bars="range" />
                <ChartEmpty v-else-if="!hasJobs" :icon="ChartColumnBig"
                    :title="t('dashboard.activity.noJobs', { days: range })"
                    :detail="t('dashboard.activity.noJobsDetail')" />
                <div v-else class="h-full" role="img" :aria-label="outcomesSummary">
                    <ChartContainer :config="outcomesConfig" :cursor="true">
                        <VisXYContainer :data="outcomesData" :duration="duration">
                            <VisStackedBar :x="(_d: unknown, i: number) => i"
                                :y="outcomeY"
                                :color="outcomeColor" :rounded-corners="3" :bar-padding="barPadding" :bar-max-width="36" />
                            <VisAxis type="x" :tick-values="ticks" :tick-format="dayLabel" :grid-line="false"
                                :tick-line="false" :domain-line="true" />
                            <VisAxis type="y" :tick-format="countTick" :num-ticks="4" :tick-line="false" :domain-line="false" />
                            <ChartTooltip />
                            <ChartCrosshair :template="outcomesTooltip" :color="outcomeColor" />
                        </VisXYContainer>
                    </ChartContainer>
                </div>
            </ChartCard>

            <!-- Success rate: a line through the days that had finished jobs -->
            <ChartCard :title="t('dashboard.activity.successRate')" :loading="loading" :refreshing="refreshing"
                data-testid="chart-rate">
                <template #headline>
                    <p class="text-3xl font-semibold tracking-tight tabular-nums">
                        {{ formatPercent(summary?.current.rate, { digits: 1 }) }}
                    </p>
                    <p v-if="rateTrend" class="flex items-center gap-1 text-xs" :class="rateTrend.tone"
                        data-testid="rate-trend">
                        <component :is="rateTrend.icon" class="size-3.5 shrink-0" aria-hidden="true" />
                        {{ rateTrend.text }}
                    </p>
                </template>
                <ChartSkeleton v-if="loading" :bars="range" />
                <ChartEmpty v-else-if="!hasJobs" :icon="ChartColumnBig"
                    :title="t('dashboard.activity.noJobs', { days: range })"
                    :detail="t('dashboard.activity.noJobsDetail')" />
                <div v-else class="h-full" role="img" :aria-label="rateSummary">
                    <ChartContainer :config="rateConfig" :cursor="true">
                        <VisXYContainer :data="rateData" :duration="duration" :y-domain="[0, 100]"
                            :x-domain="[-0.5, rateData.length - 0.5]">
                            <VisLine :x="(_d: unknown, i: number) => i" :y="(d: any) => d.value"
                                :color="RATE_LINE" :line-width="1.5" curve-type="linear" />
                            <VisScatter :x="(_d: unknown, i: number) => i" :y="(d: any) => d.value"
                                :color="pointColor" :size="7" stroke-color="var(--card)" :stroke-width="1.5" />
                            <VisAxis type="x" :tick-values="ticks" :tick-format="dayLabel" :grid-line="false"
                                :tick-line="false" :domain-line="true" />
                            <VisAxis type="y" :tick-values="[0, 50, 100]" :tick-format="percentTick"
                                :tick-line="false" :domain-line="false" />
                            <ChartTooltip />
                            <ChartCrosshair :template="rateTooltip" :color="pointColor" />
                        </VisXYContainer>
                    </ChartContainer>
                </div>
            </ChartCard>

            <!-- Data added per day: bars, with the period's daily average -->
            <ChartCard :title="t('dashboard.activity.dataAdded')" :loading="loading" :refreshing="refreshing"
                data-testid="chart-size">
                <template #legend>
                    <span v-if="!loading && hasData" class="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <span class="w-3 border-t-2 border-dashed border-muted-foreground" aria-hidden="true" />
                        {{ t('dashboard.activity.average') }}
                    </span>
                </template>
                <template #headline>
                    <p class="text-3xl font-semibold tracking-tight tabular-nums">{{ formatBytes(summary?.current.bytes ?? 0) }}</p>
                    <p v-if="hasData" class="text-xs text-muted-foreground">
                        {{ t('dashboard.activity.perDay', { size: formatBytes(summary?.bytesPerDay ?? 0) }) }}
                    </p>
                </template>
                <ChartSkeleton v-if="loading" :bars="range" />
                <ChartEmpty v-else-if="!hasData" :icon="HardDriveUpload"
                    :title="t('dashboard.activity.noData', { days: range })"
                    :detail="t('dashboard.activity.noDataDetail')" />
                <div v-else class="h-full" role="img" :aria-label="sizeSummary">
                    <ChartContainer :config="sizeConfig" :cursor="true">
                        <VisXYContainer :data="sizeData" :duration="duration">
                            <VisStackedBar :x="(_d: unknown, i: number) => i" :y="[(d: any) => d.value]"
                                :color="SIZE_COLOR" :rounded-corners="3" :bar-padding="barPadding" :bar-max-width="36" />
                            <VisPlotline axis="y" :value="averageLine" color="var(--muted-foreground)" :line-width="1"
                                :line-style="[4, 4]" :duration="duration" />
                            <VisAxis type="x" :tick-values="ticks" :tick-format="dayLabel" :grid-line="false"
                                :tick-line="false" :domain-line="true" />
                            <VisAxis type="y" :tick-format="sizeTick" :num-ticks="4" :tick-line="false" :domain-line="false" />
                            <ChartTooltip />
                            <ChartCrosshair :template="sizeTooltip" :color="SIZE_COLOR" />
                        </VisXYContainer>
                    </ChartContainer>
                </div>
            </ChartCard>
        </div>

        <!-- Every value of the three charts, for screen readers. -->
        <table v-if="summary && (hasJobs || hasData)" class="sr-only">
            <caption>{{ t('dashboard.activity.tableCaption') }}</caption>
            <thead>
                <tr>
                    <th scope="col">{{ t('dashboard.activity.colDay') }}</th>
                    <th scope="col">{{ t('dashboard.activity.succeeded') }}</th>
                    <th v-if="hasPartial" scope="col">{{ t('dashboard.activity.partial') }}</th>
                    <th scope="col">{{ t('dashboard.activity.failed') }}</th>
                    <th scope="col">{{ t('dashboard.activity.successRate') }}</th>
                    <th scope="col">{{ t('dashboard.activity.dataAdded') }}</th>
                </tr>
            </thead>
            <tbody>
                <tr v-for="d in days" :key="d.date">
                    <th scope="row">{{ formatShortDate(d.date) }}</th>
                    <td>{{ formatCount(d.succeeded) }}</td>
                    <td v-if="hasPartial">{{ formatCount(d.partial) }}</td>
                    <td>{{ formatCount(d.failed) }}</td>
                    <td>{{ formatPercent(d.rate, { digits: 1 }) }}</td>
                    <td>{{ formatBytes(d.bytes) }}</td>
                </tr>
            </tbody>
        </table>
    </section>
</template>
