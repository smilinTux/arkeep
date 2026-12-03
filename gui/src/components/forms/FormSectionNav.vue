<script setup lang="ts">
/**
 * FormSectionNav is the jump bar at the top of a sectioned sheet form: one
 * chip per section, the one being read highlighted, and a red dot on a
 * section with an error. On a phone it scrolls sideways.
 */
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FormSectionLink } from '@/lib/formSections'

const props = defineProps<{
    sections: FormSectionLink[]
    active: string
}>()

const emit = defineEmits<{ select: [id: string] }>()

const { t } = useI18n()
const bar = ref<HTMLElement | null>(null)

// Keep the active chip in view when the bar is wider than the screen.
watch(() => props.active, () => {
    nextTick(() => {
        bar.value?.querySelector<HTMLElement>('[aria-current="true"]')
            ?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    })
})
</script>

<template>
    <nav ref="bar" :aria-label="t('formSections.nav')"
        class="flex gap-1.5 overflow-x-auto border-b bg-background px-4 py-2 [scrollbar-width:none] sm:px-6 [&::-webkit-scrollbar]:hidden">
        <button v-for="s in props.sections" :key="s.id" type="button" :data-testid="`section-link-${s.id}`"
            :aria-current="s.id === props.active ? 'true' : undefined"
            class="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full border px-3 text-xs font-medium transition-colors outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :class="s.id === props.active
                ? 'border-primary/40 bg-primary/10 text-primary-text'
                : 'border-transparent text-muted-foreground hover:bg-muted hover:text-foreground'"
            @click="emit('select', s.id)">
            {{ s.label }}
            <span v-if="s.invalid" class="size-1.5 rounded-full bg-destructive" aria-hidden="true" />
            <span v-if="s.invalid" class="sr-only">{{ t('formSections.hasErrors') }}</span>
        </button>
    </nav>
</template>
