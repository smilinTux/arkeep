<script setup lang="ts">
/**
 * FormErrorSummary sits at the top of a sectioned sheet form after a save
 * that failed validation: it says which sections need attention, with a
 * button that jumps to each one.
 */
import { useI18n } from 'vue-i18n'
import { AlertCircle } from '@lucide/vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import type { FormSectionLink } from '@/lib/formSections'

const props = defineProps<{ sections: FormSectionLink[] }>()
const emit = defineEmits<{ select: [id: string] }>()
const { t } = useI18n()
</script>

<template>
    <Alert v-if="props.sections.length" variant="destructive" role="alert" data-testid="form-error-summary"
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
        </AlertDescription>
    </Alert>
</template>
