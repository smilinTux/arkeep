<script setup lang="ts">
/**
 * ErrorDetails is the raw text behind a humane error message, folded away
 * in a disclosure with a copy button, for a bug report or a search.
 */
import { useClipboard } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { Check, Copy } from '@lucide/vue'

defineProps<{ text: string }>()

const { t } = useI18n()
const { copy, copied, isSupported } = useClipboard({ legacy: true })
</script>

<template>
    <details class="group/details text-xs" data-testid="error-details">
        <summary class="cursor-pointer select-none text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring">
            {{ t('errors.details') }}
        </summary>
        <div class="mt-1.5 flex items-start gap-2">
            <pre class="max-h-40 min-w-0 flex-1 overflow-auto rounded-md bg-muted p-2 font-mono whitespace-pre-wrap break-words">{{ text }}</pre>
            <button v-if="isSupported" type="button"
                class="shrink-0 rounded-md p-1 text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                :aria-label="copied ? t('errors.copied') : t('errors.copy')" :title="copied ? t('errors.copied') : t('errors.copy')"
                @click="copy(text)">
                <Check v-if="copied" class="size-3.5" aria-hidden="true" />
                <Copy v-else class="size-3.5" aria-hidden="true" />
            </button>
        </div>
    </details>
</template>
