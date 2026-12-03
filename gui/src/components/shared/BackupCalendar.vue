<script setup lang="ts">
/**
 * BackupCalendar shows a year of backups at a glance: one cell per UTC day,
 * weeks by weekdays, coloured by the worst outcome of the day (running,
 * failed, partial, missed, succeeded) or, in the "Data added" view, shaded
 * by how much data the day's backups added. Days before the agent, policy or
 * destination existed are dimmed. Each cell is a button labelled with its
 * day: hovering or focusing it shows the details under the grid, arrow keys
 * move between days and selecting one opens the jobs of that day.
 *
 * Without an agent, policy or destination it shows the whole fleet. refresh()
 * is exposed for pages that refresh it themselves; with live, it follows
 * job changes on its own.
 */
import { computed, nextTick, onMounted, ref, useId, useTemplateRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useLocalStorage } from '@vueuse/core'
import { RotateCw } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import {
    buildCalendar,
    calendarFetchDays,
    calendarTotals,
    cellLabel,
    type CalendarCell,
    type CalendarResponse,
    type DayOutcome,
} from '@/lib/calendar'
import { requestOrder } from '@/lib/requestOrder'
import { api } from '@/services/api'
import type { ApiResponse } from '@/types'

const props = defineProps<{
    agentId?: string
    policyId?: string
    destinationId?: string
    /** Follow job changes without the page asking. */
    live?: boolean
}>()

const { t, locale } = useI18n()
const router = useRouter()
const helpId = useId()

type Mode = 'outcome' | 'data'
const storedMode = useLocalStorage<string>('arkeep:backup-calendar-mode', 'outcome')
const mode = computed<Mode>({
    get: () => (storedMode.value === 'data' ? 'data' : 'outcome'),
    set: (v) => { storedMode.value = v },
})

const data = ref<CalendarResponse | null>(null)
const loading = ref(true)
const error = ref(false)

const scopeQuery = computed(() => {
    const q: Record<string, string> = {}
    if (props.agentId) q.agent_id = props.agentId
    if (props.policyId) q.policy_id = props.policyId
    if (props.destinationId) q.destination_id = props.destinationId
    return q
})

const beginRequest = requestOrder()

async function refresh({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet && !data.value) loading.value = true
    try {
        const params = new URLSearchParams({ days: String(calendarFetchDays()), ...scopeQuery.value })
        const res = await api<ApiResponse<CalendarResponse>>(`/api/v1/dashboard/calendar?${params}`)
        if (!request.show()) return
        if (!Array.isArray(res?.data?.items)) throw new Error('unexpected calendar answer')
        data.value = res.data
        error.value = false
    } catch {
        if (request.stale) return
        if (!quiet || !data.value) error.value = true
    } finally {
        if (!request.stale) loading.value = false
    }
}

onMounted(() => refresh())
watch(scopeQuery, () => {
    data.value = null
    refresh()
})
if (props.live) useLiveRefresh('jobs', refresh)
defineExpose({ refresh })

const grid = computed(() => (locale.value, buildCalendar(data.value?.items ?? [], data.value?.since ?? null)))
const totals = computed(() => calendarTotals(grid.value.cells))
const today = computed(() => grid.value.cells.length - 1)

const summary = computed(() => {
    const tt = totals.value
    if (tt.active === 0) return t('calendar.summaryNone')
    const parts = [t('calendar.summaryActive', tt.active, { named: { n: tt.active } })]
    if (tt.failed) parts.push(t('calendar.summaryFailed', tt.failed, { named: { n: tt.failed } }))
    if (tt.partial) parts.push(t('calendar.summaryPartial', tt.partial, { named: { n: tt.partial } }))
    if (tt.missed) parts.push(t('calendar.summaryMissed', tt.missed, { named: { n: tt.missed } }))
    return parts.join(' · ')
})

// ── Interaction ────────────────────────────────────────────────────────────

/** The cell with tabindex 0 (roving focus) and the one whose details show. */
const focusIndex = ref<number | null>(null)
const hoverIndex = ref<number | null>(null)
const tabIndex = computed(() => focusIndex.value ?? today.value)
const shown = computed<CalendarCell | null>(() => {
    const i = hoverIndex.value ?? focusIndex.value
    return i === null ? null : grid.value.cells[i] ?? null
})
const shownLabel = computed(() => (locale.value, shown.value ? cellLabel(shown.value) : ''))

const gridEl = useTemplateRef<HTMLElement>('gridEl')
const scroller = useTemplateRef<HTMLElement>('scroller')

function focusCell(i: number) {
    const last = grid.value.cells.length - 1
    const target = Math.min(Math.max(i, 0), last)
    focusIndex.value = target
    void nextTick(() => gridEl.value?.querySelector<HTMLElement>(`[data-index="${target}"]`)?.focus())
}

const KEY_STEP: Record<string, number> = { ArrowUp: -1, ArrowDown: 1, ArrowLeft: -7, ArrowRight: 7 }

function onKeydown(e: KeyboardEvent, cell: CalendarCell) {
    if (e.key in KEY_STEP) focusCell(cell.index + KEY_STEP[e.key]!)
    else if (e.key === 'Home') focusCell(0)
    else if (e.key === 'End') focusCell(grid.value.cells.length - 1)
    else return
    e.preventDefault()
}

function openDay(cell: CalendarCell) {
    void router.push({ path: '/jobs', query: { day: cell.date, type: 'backup', ...scopeQuery.value } })
}

// The newest weeks matter most: a grid wider than the screen starts
// scrolled to its end.
watch(() => grid.value.cells.length, async (n) => {
    if (!n) return
    await nextTick()
    if (scroller.value) scroller.value.scrollLeft = scroller.value.scrollWidth
})

// ── Look ───────────────────────────────────────────────────────────────────

// Literal class names so Tailwind generates them. Missed is an outline, not
// a fill, so it reads apart from the outcomes without its colour.
const OUTCOME_CLASS: Record<DayOutcome, string> = {
    ok: 'bg-status-healthy-solid',
    partial: 'bg-status-warning-solid',
    failed: 'bg-status-failing-solid',
    running: 'bg-status-running-solid',
    missed: 'bg-transparent ring-[1.5px] ring-inset ring-status-stale-solid',
    none: 'bg-foreground/[0.07]',
}
const LEVEL_CLASS = ['bg-foreground/[0.07]', 'bg-primary/30', 'bg-primary/50', 'bg-primary/75', 'bg-primary'] as const

function cellClass(cell: CalendarCell): string {
    if (cell.before) return 'bg-foreground/[0.025]'
    return mode.value === 'data' ? LEVEL_CLASS[cell.level] : OUTCOME_CLASS[cell.outcome]
}

const LEGEND: { outcome: DayOutcome; key: string }[] = [
    { outcome: 'ok', key: 'calendar.legend.ok' },
    { outcome: 'partial', key: 'calendar.legend.partial' },
    { outcome: 'failed', key: 'calendar.legend.failed' },
    { outcome: 'missed', key: 'calendar.legend.missed' },
    { outcome: 'none', key: 'calendar.legend.none' },
]

const weekdayLabels = computed(() => {
    const f = new Intl.DateTimeFormat(locale.value, { weekday: 'short', timeZone: 'UTC' })
    // 2024-01-01 was a Monday; rows 0, 2 and 4 are labelled, like GitHub.
    return [0, 2, 4].map((row) => ({ row, label: f.format(new Date(Date.UTC(2024, 0, 1 + row))) }))
})

const title = computed(() => t('calendar.title'))
</script>

<template>
    <Card data-testid="backup-calendar">
        <CardHeader class="flex flex-row flex-wrap items-start justify-between gap-3 space-y-0">
            <div class="min-w-0">
                <CardTitle class="text-sm font-medium">{{ title }}</CardTitle>
                <div class="mt-1 text-xs text-muted-foreground" data-testid="calendar-summary">
                    <Skeleton v-if="loading" class="h-3.5 w-56" />
                    <template v-else-if="!error">{{ summary }}</template>
                </div>
            </div>
            <ToggleGroup type="single" :model-value="mode" :aria-label="t('calendar.view')"
                class="rounded-lg bg-muted p-0.5" @update:model-value="(v) => { if (v === 'outcome' || v === 'data') mode = v }">
                <ToggleGroupItem v-for="m in (['outcome', 'data'] as const)" :key="m" :value="m" size="sm"
                    class="h-7 rounded-md px-3 text-xs text-muted-foreground hover:bg-transparent hover:text-foreground data-[state=on]:bg-background data-[state=on]:text-foreground data-[state=on]:shadow-sm motion-safe:transition-[color,background-color,box-shadow]">
                    {{ t(`calendar.mode.${m}`) }}
                </ToggleGroupItem>
            </ToggleGroup>
        </CardHeader>

        <CardContent class="flex flex-col gap-3">
            <Skeleton v-if="loading" class="h-36 w-full rounded-lg" />

            <div v-else-if="error" class="flex h-36 flex-col items-center justify-center gap-2 rounded-lg border border-dashed text-center">
                <p class="text-sm text-muted-foreground">{{ t('calendar.loadFailed') }}</p>
                <Button variant="outline" size="sm" @click="refresh()">
                    <RotateCw aria-hidden="true" />{{ t('calendar.retry') }}
                </Button>
            </div>

            <template v-else>
                <div ref="scroller" class="-mx-1 overflow-x-auto px-1 pt-1 pb-2">
                    <div class="grid min-w-[42rem] grid-cols-[auto_minmax(0,1fr)] gap-x-2">
                        <!-- Month names -->
                        <span aria-hidden="true" />
                        <div class="grid h-5 grid-cols-[repeat(53,minmax(0,1fr))] gap-[3px] text-[0.7rem] text-muted-foreground"
                            aria-hidden="true">
                            <span v-for="m in grid.months" :key="`${m.col}-${m.label}`" class="col-span-4 whitespace-nowrap"
                                :style="{ gridColumnStart: m.col + 1 }">{{ m.label }}</span>
                        </div>

                        <!-- Weekday names -->
                        <div class="grid grid-rows-7 gap-[3px] text-[0.7rem] leading-none text-muted-foreground" aria-hidden="true">
                            <span v-for="w in weekdayLabels" :key="w.row" class="flex items-center"
                                :style="{ gridRowStart: w.row + 1 }">{{ w.label }}</span>
                        </div>

                        <!-- Days -->
                        <div ref="gridEl" role="group" :aria-label="t('calendar.gridLabel')" :aria-describedby="helpId"
                            class="grid grid-flow-col grid-cols-[repeat(53,minmax(0,1fr))] grid-rows-7 gap-[3px]"
                            data-testid="calendar-grid" @mouseleave="hoverIndex = null">
                            <button v-for="cell in grid.cells" :key="cell.date" type="button" :data-index="cell.index"
                                :data-outcome="cell.before ? 'before' : cell.outcome" :data-date="cell.date"
                                :tabindex="cell.index === tabIndex ? 0 : -1" :aria-label="cellLabel(cell)"
                                :aria-current="cell.index === today ? 'date' : undefined"
                                :style="{ gridColumnStart: cell.col + 1, gridRowStart: cell.row + 1 }"
                                class="relative aspect-square w-full rounded-[3px] hover:z-10 focus-visible:z-10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-card motion-safe:transition-[transform,background-color] motion-safe:duration-150 motion-safe:hover:scale-[1.35]"
                                :class="[cellClass(cell), cell.index === today ? 'outline outline-offset-1 outline-foreground/50' : 'outline-none']"
                                @mouseenter="hoverIndex = cell.index" @focus="focusIndex = cell.index"
                                @keydown="onKeydown($event, cell)" @click="openDay(cell)" />
                        </div>
                    </div>
                </div>

                <!-- Details of the day under the pointer or focus, and the legend -->
                <div class="flex flex-col gap-2 text-xs sm:flex-row sm:items-center sm:justify-between">
                    <p class="min-h-4 text-muted-foreground" aria-live="polite" data-testid="calendar-detail">
                        <span v-if="shown" class="font-medium text-foreground">{{ shownLabel }}</span>
                        <span v-else aria-hidden="true">{{ t('calendar.help') }}</span>
                    </p>
                    <span :id="helpId" class="sr-only">{{ t('calendar.help') }}</span>
                    <ul v-if="mode === 'outcome'" class="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground" :aria-label="t('calendar.legendLabel')">
                        <li v-for="l in LEGEND" :key="l.outcome" class="inline-flex items-center gap-1.5">
                            <span class="size-2.5 rounded-[2px]" :class="OUTCOME_CLASS[l.outcome]" aria-hidden="true" />{{ t(l.key) }}
                        </li>
                    </ul>
                    <div v-else class="inline-flex items-center gap-1.5 text-muted-foreground">
                        {{ t('calendar.less') }}
                        <span v-for="(c, i) in LEVEL_CLASS" :key="i" class="size-2.5 rounded-[2px]" :class="c" aria-hidden="true" />
                        {{ t('calendar.more') }}
                    </div>
                </div>
            </template>
        </CardContent>
    </Card>
</template>
