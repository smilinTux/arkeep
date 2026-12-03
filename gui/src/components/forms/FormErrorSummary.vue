<script setup lang="ts">
/**
 * FormErrorSummary sits at the top of a sectioned sheet form after a save
 * that failed validation: it says which sections need attention, with a
 * button that jumps to each one, and lists the error messages, so that an
 * error on a field that is not shown is not silent. other holds the
 * messages of fields outside any section.
 */
import { useI18n } from 'vue-i18n'
import { AlertCircle } from '@lucide/vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { computed } from 'vue'
import type { FormSectionLink } from '@/lib/formSections'

const props = defineProps<{ sections: FormSectionLink[]; other?: string[] }>()
const emit = defineEmits<{ select: [id: string] }>()
const { t } = useI18n()

const messages = computed(() => [
    ...props.sections.flatMap((s) => (s.messages ?? []).map((m) => ({ key: `${s.id}:${m}`, text: `${s.label}: ${m}` }))),
    ...(props.other ?? []).map((m) => ({ key: `:${m}`, text: m })),
])
</script>

<template>
    <Alert v-if="props.sections.length || messages.length" variant="destructive" role="alert" data-testid="form-error-summary"
        class="border-destructive/40">
        <AlertCircle />
        <AlertTitle>{{ t('formSections.errorTitle') }}</AlertTitle>
        <AlertDescription>
            <p>{{ t('formSections.errorHint') }}</p>
            <div class="mt-2 flex flex-wrap gap-1.5">
                <button v-for="s in props.sections" :key="s.id" type="button"
                    class="inline-flex h-7 items-center rounded-full border border-destructive/40 px-3 text-xs font-medium text-destructive transition-colors outline-none hover:bg-destructive/10 focus-visible:ring-[3px] focus-visible:ring-destructive/30"
                    @click="emit('select', s.id)">
                    {{ s.label }}
                </button>
            </div>
            <ul v-if="messages.length" class="mt-2 list-disc pl-4 text-xs" data-testid="form-error-messages">
                <li v-for="m in messages" :key="m.key">{{ m.text }}</li>
            </ul>
        </AlertDescription>
    </Alert>
</template>
