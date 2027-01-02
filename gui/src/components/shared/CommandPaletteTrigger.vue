<script setup lang="ts">
/**
 * The header's search button: opens the command palette, so it is reachable
 * without a keyboard (phones) and discoverable with one (the Ctrl+K hint).
 */
import { useI18n } from 'vue-i18n'
import { Search } from '@lucide/vue'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import { useCommandPalette } from '@/composables/useCommandPalette'
import { keyLabel, shortcut } from '@/lib/shortcuts'

const { t } = useI18n()
const { openPalette } = useCommandPalette()
const keys = shortcut('palette').keys
</script>

<template>
    <button type="button" data-testid="palette-trigger" :aria-label="t('commandPalette.open')"
        aria-keyshortcuts="Control+K Meta+K"
        class="inline-flex size-9 items-center justify-center gap-2 rounded-md text-sm text-muted-foreground transition-colors sm:h-9 sm:w-56 sm:justify-start sm:border sm:border-input-border sm:bg-background sm:px-2.5 sm:shadow-xs lg:w-64 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        @click="openPalette">
        <Search class="size-4 shrink-0" aria-hidden="true" />
        <span class="hidden flex-1 truncate text-left sm:inline">{{ t('commandPalette.searchButton') }}</span>
        <KbdGroup class="hidden sm:inline-flex" aria-hidden="true">
            <Kbd v-for="k in keys" :key="k">{{ keyLabel(k) }}</Kbd>
        </KbdGroup>
    </button>
</template>
