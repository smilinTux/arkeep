<script setup lang="ts">
/**
 * ChartCard frames one dashboard chart: a small title, a headline figure
 * with its caption, and the chart below at a fixed height. While a refresh
 * runs over data already shown the card dims slightly instead of flashing a
 * skeleton.
 */
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'

defineProps<{
    title: string
    /** No data yet: skeletons in place of the headline (the chart slot shows its own). */
    loading?: boolean
    /** Data shown is being replaced. */
    refreshing?: boolean
}>()
</script>

<template>
    <Card class="gap-4 py-5" :aria-busy="loading || refreshing ? 'true' : undefined">
        <CardHeader class="gap-2 px-5">
            <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <CardTitle class="text-sm font-medium text-muted-foreground">{{ title }}</CardTitle>
                <slot name="legend" />
            </div>
            <template v-if="loading">
                <Skeleton class="h-8 w-24" />
                <Skeleton class="h-3.5 w-40" />
            </template>
            <div v-else class="flex min-h-[3.6rem] flex-col gap-1 motion-safe:transition-opacity motion-safe:duration-200"
                :class="{ 'opacity-60': refreshing }">
                <slot name="headline" />
            </div>
        </CardHeader>
        <CardContent class="px-5">
            <div class="h-40 motion-safe:transition-opacity motion-safe:duration-200" :class="{ 'opacity-60': refreshing }">
                <slot />
            </div>
        </CardContent>
    </Card>
</template>
