<script setup lang="ts">
/**
 * SpaceStat is one headline figure of the storage section: a label, a large
 * value and a line that says what it is based on.
 */
defineProps<{
    label: string
    value: string
    /** Smaller text after the value, such as a ratio. */
    aside?: string
}>()
</script>

<template>
    <div class="flex min-w-0 flex-col gap-1 rounded-md border p-3 sm:p-4">
        <p class="text-xs font-medium tracking-wide text-muted-foreground uppercase">{{ label }}</p>
        <p class="flex min-w-0 flex-wrap items-baseline gap-x-2">
            <span class="truncate text-xl font-semibold tabular-nums sm:text-2xl">{{ value }}</span>
            <span v-if="aside" class="shrink-0 text-sm font-medium text-muted-foreground tabular-nums">{{ aside }}</span>
        </p>
        <p class="text-xs text-muted-foreground"><slot /></p>
    </div>
</template>
