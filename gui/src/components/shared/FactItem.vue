<script setup lang="ts">
/**
 * FactItem is one labelled value in a FactList-style <dl>: a caption above the
 * value, so values line up in a grid and labels never squeeze them.
 */
defineProps<{
    label: string
    /** The value; the default slot replaces it with richer content. */
    value?: string | number | null
    mono?: boolean
}>()
</script>

<template>
    <div class="flex min-w-0 flex-col gap-1">
        <dt class="text-xs text-muted-foreground">{{ label }}</dt>
        <dd class="text-sm font-medium break-words" :class="{ 'font-mono text-xs leading-5': mono }">
            <slot>{{ value ?? '' }}</slot>
        </dd>
    </div>
</template>
