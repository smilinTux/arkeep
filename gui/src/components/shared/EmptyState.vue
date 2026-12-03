<script setup lang="ts">
/**
 * EmptyState is what a list or a section shows when it has nothing yet: an
 * icon, a title, one sentence on what fills it, and an optional next step
 * in the default slot (a button such as "New policy"). compact is the
 * smaller form for a section inside a card or a detail page.
 */
import type { Component } from 'vue'

withDefaults(defineProps<{
    icon: Component
    title: string
    description?: string
    compact?: boolean
}>(), {
    description: undefined,
    compact: false,
})
</script>

<template>
    <div class="flex flex-col items-center justify-center gap-3 px-4 text-center"
        :class="compact ? 'py-10' : 'py-16'" data-testid="empty-state">
        <div class="rounded-full bg-muted" :class="compact ? 'p-3' : 'p-4'">
            <component :is="icon" class="text-muted-foreground" :class="compact ? 'size-6' : 'size-8'" aria-hidden="true" />
        </div>
        <div class="max-w-sm">
            <p class="font-medium" :class="{ 'text-sm': compact }">{{ title }}</p>
            <p v-if="description" class="mt-1 text-muted-foreground" :class="compact ? 'text-xs' : 'text-sm'">
                {{ description }}
            </p>
        </div>
        <slot />
    </div>
</template>
