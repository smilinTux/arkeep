<script setup lang="ts" generic="T extends string">
/**
 * ChoiceCard is one option of a radio group drawn as a card: a native radio,
 * a title and an optional description. Group cards in a <fieldset> with a
 * <legend>, and give them the same name.
 */
import type { HTMLAttributes } from 'vue'
import { cn } from '@/lib/utils'

const props = defineProps<{
    name: string
    value: T
    modelValue: T
    title: string
    description?: string
    disabled?: boolean
    class?: HTMLAttributes['class']
}>()

const emit = defineEmits<{
    'update:modelValue': [value: T]
}>()
</script>

<template>
    <label
        data-slot="choice-card"
        :class="cn(
            'flex cursor-pointer gap-3 rounded-md border bg-card p-3 transition-colors hover:bg-accent/40',
            'has-checked:border-primary has-checked:bg-primary/5 dark:has-checked:bg-primary/10',
            'has-focus-visible:ring-[3px] has-focus-visible:ring-ring/50',
            'has-disabled:cursor-not-allowed has-disabled:opacity-60 has-disabled:hover:bg-card',
            props.class,
        )"
    >
        <input type="radio" class="mt-0.5 size-4 shrink-0 accent-primary outline-none dark:scheme-dark"
            :name="name" :value="value" :checked="modelValue === value" :disabled="disabled"
            @change="emit('update:modelValue', value)" />
        <span class="flex min-w-0 flex-col gap-0.5">
            <span class="text-sm font-medium leading-snug">{{ title }}</span>
            <span v-if="description" class="text-xs leading-normal text-muted-foreground">{{ description }}</span>
            <slot />
        </span>
    </label>
</template>
