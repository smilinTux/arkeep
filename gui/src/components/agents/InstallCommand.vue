<script setup lang="ts">
/**
 * One step of the "Add agent" dialog: a titled block of commands (or a
 * settings file) with a copy button. collapsible: folded until asked for.
 */
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronRight, Copy } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

const props = defineProps<{
    id: string
    title: string
    code: string
    shell: 'sh' | 'powershell' | 'env'
    copied?: boolean
    /** An alternative to the step before it. */
    alternative?: boolean
    collapsible?: boolean
}>()

defineEmits<{ copy: [] }>()

const { t } = useI18n()
const expanded = ref(!props.collapsible)
</script>

<template>
    <div :class="cn('overflow-hidden rounded-lg border', alternative ? 'border-dashed bg-transparent' : 'bg-muted/40 dark:bg-muted/20')"
        :data-testid="`install-step-${id}`">
        <div class="flex items-center gap-2 py-1.5 pr-1.5 pl-3">
            <button v-if="collapsible" type="button" :aria-expanded="expanded" :aria-controls="`install-code-${id}`"
                class="-ml-1 flex min-w-0 flex-1 items-center gap-1 rounded-sm text-left text-xs font-medium focus-visible:outline-2 focus-visible:outline-ring"
                @click="expanded = !expanded">
                <ChevronRight :class="cn('size-3.5 shrink-0 text-muted-foreground transition-transform duration-200', expanded && 'rotate-90')"
                    aria-hidden="true" />
                <span class="truncate">{{ title }}</span>
            </button>
            <span v-else :class="cn('min-w-0 flex-1 truncate text-xs font-medium', alternative && 'text-muted-foreground')">{{ title }}</span>
            <span class="hidden shrink-0 font-mono text-[10px] tracking-wide text-muted-foreground/80 uppercase sm:inline">
                {{ t(`addAgent.shells.${shell}`) }}
            </span>
            <Button variant="ghost" size="sm" class="h-7 shrink-0 gap-1.5 px-2 text-xs"
                :data-testid="`install-copy-${id}`" @click="$emit('copy')">
                <component :is="copied ? Check : Copy" :class="cn('size-3.5', copied && 'text-status-healthy')" aria-hidden="true" />
                <span aria-live="polite">{{ copied ? t('addAgent.copied') : t('addAgent.copy') }}</span>
                <span class="sr-only">: {{ title }}</span>
            </Button>
        </div>
        <pre v-show="expanded" :id="`install-code-${id}`" tabindex="0" :aria-label="title"
            class="overflow-x-auto border-t px-3 py-2.5 font-mono text-[11.5px] leading-relaxed whitespace-pre text-foreground/90 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:text-xs"><code>{{ code }}</code></pre>
    </div>
</template>
