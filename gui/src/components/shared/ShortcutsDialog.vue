<script setup lang="ts">
/**
 * ShortcutsDialog ("?") lists every keyboard shortcut of lib/shortcuts.ts,
 * grouped, with the keys as keycaps. It is the one place they are documented.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import { useCommandPalette } from '@/composables/useCommandPalette'
import { keyLabel, SHORTCUTS, type Shortcut } from '@/lib/shortcuts'

const { t } = useI18n()
const { shortcutsOpen } = useCommandPalette()

const GROUPS: { id: Shortcut['group']; heading: string }[] = [
    { id: 'general', heading: 'shortcuts.groups.general' },
    { id: 'navigation', heading: 'shortcuts.groups.navigation' },
]

const groups = computed(() => GROUPS.map((g) => ({
    ...g,
    items: SHORTCUTS.filter((s) => s.group === g.id),
})))
</script>

<template>
    <Dialog v-model:open="shortcutsOpen">
        <DialogContent class="gap-5 sm:max-w-md">
            <DialogHeader>
                <DialogTitle>{{ t('shortcuts.title') }}</DialogTitle>
                <DialogDescription>{{ t('shortcuts.description') }}</DialogDescription>
            </DialogHeader>
            <section v-for="group in groups" :key="group.id" class="space-y-2" :data-testid="`shortcuts-${group.id}`">
                <h3 class="text-xs font-medium text-muted-foreground">{{ t(group.heading) }}</h3>
                <dl class="divide-y rounded-lg border">
                    <div v-for="s in group.items" :key="s.id" class="flex items-center justify-between gap-4 px-3 py-2 text-sm">
                        <dt>{{ t(s.label) }}</dt>
                        <dd>
                            <KbdGroup :aria-label="s.keys.map((k) => keyLabel(k)).join(' ')">
                                <template v-for="(k, i) in s.keys" :key="i">
                                    <span v-if="i > 0 && s.keys[0] !== 'Mod'" class="text-xs text-muted-foreground" aria-hidden="true">{{ t('shortcuts.then') }}</span>
                                    <Kbd aria-hidden="true">{{ keyLabel(k) }}</Kbd>
                                </template>
                            </KbdGroup>
                        </dd>
                    </div>
                </dl>
            </section>
        </DialogContent>
    </Dialog>
</template>
