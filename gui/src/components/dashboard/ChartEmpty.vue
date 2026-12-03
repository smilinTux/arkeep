<script setup lang="ts">
/**
 * ChartEmpty takes a chart's place when it has nothing to draw, instead of
 * empty axes that suggest a value of zero: an icon, a title and one sentence,
 * in the same height as the chart so the cards of a row stay aligned.
 */
import type { Component } from 'vue'

defineProps<{
    icon: Component
    title: string
    detail?: string
}>()
</script>

<template>
    <div class="flex h-full flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border px-4 text-center"
        data-testid="chart-empty">
        <div class="rounded-full bg-muted p-2.5">
            <component :is="icon" class="size-5 text-muted-foreground" aria-hidden="true" />
        </div>
        <p class="text-sm font-medium">{{ title }}</p>
        <p v-if="detail" class="max-w-64 text-xs text-muted-foreground">{{ detail }}</p>
    </div>
</template>
