<script setup lang="ts">
/**
 * FormSection is one titled group of fields in a sectioned sheet form
 * (PolicySheet, DestinationSheet): an icon, a title, one line of help and
 * then its fields. The section's id is its jump target in FormSectionNav, and
 * an invalid section is outlined in the destructive tone.
 *
 * A collapsible section (the advanced options) shows only its header until
 * opened; while closed the header says what is set inside (summary), and it
 * opens by itself when a field inside fails validation.
 */
import { computed, watch, type Component } from 'vue'
import { ChevronDown } from '@lucide/vue'
import { cn } from '@/lib/utils'

const props = defineProps<{
    id: string
    title: string
    description?: string
    icon?: Component
    invalid?: boolean
    collapsible?: boolean
    /** What is set inside a closed collapsible section. */
    summary?: string
}>()

const open = defineModel<boolean>('open', { default: true })

watch(() => props.invalid, (invalid) => { if (invalid) open.value = true })

const expanded = computed(() => !props.collapsible || open.value)
const bodyId = computed(() => `${props.id}-body`)
</script>

<template>
    <section :id="props.id" data-form-section tabindex="-1" :aria-labelledby="`${props.id}-title`"
        :class="cn('flex scroll-mt-3 flex-col rounded-xl border bg-card text-card-foreground shadow-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50',
            props.invalid && 'border-destructive/50')">
        <component :is="props.collapsible ? 'button' : 'header'"
            :type="props.collapsible ? 'button' : undefined"
            :aria-expanded="props.collapsible ? open : undefined"
            :aria-controls="props.collapsible ? bodyId : undefined"
            :class="cn('flex w-full items-start gap-3 p-4 text-left sm:p-5',
                expanded && 'pb-0 sm:pb-0',
                props.collapsible && 'rounded-xl outline-none transition-colors hover:bg-muted/40 focus-visible:ring-[3px] focus-visible:ring-ring/50')"
            @click="props.collapsible && (open = !open)">
            <span v-if="props.icon" aria-hidden="true"
                :class="cn('flex size-8 shrink-0 items-center justify-center rounded-lg',
                    props.invalid ? 'bg-destructive/10 text-destructive' : 'bg-primary/10 text-primary-text')">
                <component :is="props.icon" class="size-4" />
            </span>
            <span class="min-w-0 flex-1 pt-0.5">
                <span :id="`${props.id}-title`" role="heading" aria-level="3"
                    class="block text-sm font-semibold leading-tight">{{ props.title }}</span>
                <span v-if="props.description" class="mt-1 block text-xs text-muted-foreground">{{ props.description }}</span>
                <span v-if="props.collapsible && !open && props.summary"
                    class="mt-1.5 block text-xs font-medium text-foreground/80" data-testid="section-summary">{{ props.summary }}</span>
            </span>
            <span v-if="$slots.actions && expanded" class="flex shrink-0 items-center gap-2" @click.stop>
                <slot name="actions" />
            </span>
            <ChevronDown v-if="props.collapsible" aria-hidden="true"
                class="mt-1.5 size-4 shrink-0 text-muted-foreground transition-transform duration-200"
                :class="open ? 'rotate-180' : ''" />
        </component>
        <div v-if="expanded" :id="bodyId" class="flex flex-col gap-5 p-4 pt-5 sm:p-5 sm:pt-5">
            <slot />
        </div>
    </section>
</template>
