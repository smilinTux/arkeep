<script setup lang="ts">
/**
 * ChartSkeleton is the loading state of a bar chart: a row of pulsing bars
 * of fixed, varied heights in place of the chart, so the card keeps its
 * shape and the page does not jump when the data arrives.
 */
import { Skeleton } from '@/components/ui/skeleton'

withDefaults(defineProps<{ bars?: number }>(), { bars: 14 })

// Fixed heights (percent): a skeleton that changes on every render flickers.
const HEIGHTS = [38, 62, 45, 80, 55, 30, 70, 48, 90, 58, 35, 66, 52, 75]
</script>

<template>
    <div class="flex h-full items-end gap-1.5 border-b border-border/60 pb-px" aria-hidden="true"
        data-testid="chart-skeleton">
        <Skeleton v-for="i in bars" :key="i" class="flex-1 rounded-b-none rounded-t-sm"
            :style="{ height: `${HEIGHTS[(i - 1) % HEIGHTS.length]}%` }" />
    </div>
</template>
