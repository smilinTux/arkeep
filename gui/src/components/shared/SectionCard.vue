<script setup lang="ts">
/**
 * SectionCard is one section of a detail page tab: a titled card with an
 * optional one-line description and actions on the right. Sections share one
 * padding, radius and heading size, so every tab reads the same.
 */
import type { HTMLAttributes } from 'vue'
import { cn } from '@/lib/utils'

const props = defineProps<{
    title?: string
    description?: string
    class?: HTMLAttributes['class']
    /** Classes of the body, e.g. p-0 for a table that runs to the edges. */
    bodyClass?: HTMLAttributes['class']
}>()
</script>

<template>
    <section :class="cn('flex flex-col rounded-xl border bg-card text-card-foreground shadow-xs', props.class)">
        <header v-if="title || $slots.actions" class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 px-4 pt-4 sm:px-5">
            <div class="min-w-0">
                <h2 v-if="title" class="text-base font-semibold">{{ title }}</h2>
                <p v-if="description" class="mt-0.5 text-sm text-muted-foreground">{{ description }}</p>
            </div>
            <div v-if="$slots.actions" class="flex flex-wrap items-center gap-2">
                <slot name="actions" />
            </div>
        </header>
        <div :class="cn('flex flex-col gap-4 px-4 py-4 sm:px-5', props.bodyClass)">
            <slot />
        </div>
    </section>
</template>
