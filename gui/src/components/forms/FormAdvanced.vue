<script setup lang="ts">
/**
 * FormAdvanced folds away the options most people leave alone. Closed, it
 * shows one line saying what is set inside ("Pre-backup hook, Healthchecks
 * ping"), so nothing hidden is a surprise. It opens by itself when a field
 * inside fails validation.
 */
import { watch } from 'vue'
import { ChevronDown } from '@lucide/vue'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'

const open = defineModel<boolean>('open', { default: false })

const props = defineProps<{
    title: string
    /** What is set inside, shown while closed. */
    summary?: string
    invalid?: boolean
}>()

watch(() => props.invalid, (invalid) => { if (invalid) open.value = true })
</script>

<template>
    <Collapsible v-model:open="open" class="rounded-lg border border-dashed data-[state=open]:border-solid">
        <CollapsibleTrigger as-child>
            <button type="button"
                class="flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-2 text-left transition-colors outline-none hover:bg-muted/50 focus-visible:ring-[3px] focus-visible:ring-ring/50">
                <span class="min-w-0 flex-1">
                    <span class="block text-sm font-medium">{{ props.title }}</span>
                    <span v-if="props.summary && !open" class="block truncate text-xs text-muted-foreground">{{ props.summary }}</span>
                </span>
                <span v-if="props.invalid" class="size-2 shrink-0 rounded-full bg-destructive" aria-hidden="true" />
                <ChevronDown class="size-4 shrink-0 text-muted-foreground transition-transform duration-200"
                    :class="open ? 'rotate-180' : ''" aria-hidden="true" />
            </button>
        </CollapsibleTrigger>
        <CollapsibleContent>
            <div class="flex flex-col gap-5 border-t px-3 py-4">
                <slot />
            </div>
        </CollapsibleContent>
    </Collapsible>
</template>
