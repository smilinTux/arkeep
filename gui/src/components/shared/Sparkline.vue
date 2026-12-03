<script setup lang="ts">
/**
 * Sparkline is a tiny bar chart in plain SVG, cheap enough for every tile or
 * table row: one bar per point, its height from the value and its colour
 * from a status, an empty point a short muted tick on the baseline. The
 * whole chart is one image with a summary label for screen readers; each bar
 * carries its own label as a tooltip.
 */
import { computed, type HTMLAttributes } from 'vue'
import { cn } from '@/lib/utils'
import type { Status } from '@/lib/status'

export interface SparkPoint {
    value: number
    /** Colour of the bar; null draws a muted bar. */
    status: Status | null
    /** Tooltip of the bar ("Mon 1 Dec: 2 succeeded"). */
    label?: string
}

const props = defineProps<{
    points: SparkPoint[]
    /** Summary read by screen readers ("Last 14 days: 12 good, 2 failed"). */
    label: string
    class?: HTMLAttributes['class']
}>()

const BAR = 4
const GAP = 2
const HEIGHT = 20
/** Shortest bar of a point with a value, so one run still reads as a bar. */
const MIN_BAR = 9

// Literal class names so Tailwind generates them.
const FILL: Record<Status, string> = {
    healthy: 'fill-status-healthy-solid',
    warning: 'fill-status-warning-solid',
    failing: 'fill-status-failing-solid',
    stale: 'fill-status-stale-solid',
    running: 'fill-status-running-solid',
    idle: 'fill-status-idle-solid',
}

const width = computed(() => Math.max(props.points.length * (BAR + GAP) - GAP, 1))

const bars = computed(() => {
    const max = Math.max(1, ...props.points.map((p) => p.value))
    return props.points.map((p, i) => {
        // A square root keeps a day with one run visible beside a day with ten.
        const h = p.value > 0 ? MIN_BAR + (HEIGHT - MIN_BAR) * Math.sqrt(p.value / max) : 2
        return {
            x: i * (BAR + GAP),
            y: HEIGHT - h,
            h,
            fill: p.value > 0 && p.status ? FILL[p.status] : 'fill-muted-foreground/25',
            label: p.label,
        }
    })
})
</script>

<template>
    <svg :viewBox="`0 0 ${width} ${HEIGHT}`" :width="width" :height="HEIGHT" role="img" :aria-label="label"
        preserveAspectRatio="none" :class="cn('block overflow-visible', props.class)" data-testid="sparkline">
        <rect v-for="(bar, i) in bars" :key="i" :x="bar.x" :y="bar.y" :width="BAR" :height="bar.h" rx="1"
            :class="bar.fill">
            <title v-if="bar.label">{{ bar.label }}</title>
        </rect>
    </svg>
</template>
