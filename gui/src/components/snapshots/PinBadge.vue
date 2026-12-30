<script setup lang="ts">
/** PinBadge marks a pinned snapshot in a list; the note is its tooltip. */
import { useI18n } from 'vue-i18n'
import { Pin } from '@lucide/vue'
import { Badge } from '@/components/ui/badge'
import type { Snapshot } from '@/types'

defineProps<{ snapshot: Snapshot }>()
const { t } = useI18n()
</script>

<template>
    <Badge v-if="snapshot.pin" variant="secondary" class="gap-1" :title="snapshot.pin.note || undefined" data-testid="pin-badge">
        <Pin aria-hidden="true" />
        {{ t('pin.badge') }}
    </Badge>
</template>
