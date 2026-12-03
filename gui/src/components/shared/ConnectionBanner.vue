<script setup lang="ts">
/**
 * ConnectionBanner is a slim line under the header while the browser is
 * offline, or while live updates have been down for a while (the WebSocket
 * did not reconnect within UNAVAILABLE_AFTER_MS): pages then only change
 * when refreshed by hand.
 */
import { computed } from 'vue'
import { useOnline } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { CloudOff, WifiOff } from '@lucide/vue'
import { liveUpdatesUnavailable } from '@/services/websocket'

const { t } = useI18n()
const online = useOnline()

const state = computed(() => (!online.value ? 'offline' : liveUpdatesUnavailable.value ? 'live' : null))
</script>

<template>
    <div role="status" aria-live="polite">
        <div v-if="state" data-testid="connection-banner" :data-state="state"
            class="flex items-center gap-2 border-b bg-status-warning-soft px-4 py-1.5 text-sm text-status-warning">
            <WifiOff v-if="state === 'offline'" class="size-4 shrink-0" aria-hidden="true" />
            <CloudOff v-else class="size-4 shrink-0" aria-hidden="true" />
            <span>{{ state === 'offline' ? t('connection.offline') : t('connection.liveUnavailable') }}</span>
        </div>
    </div>
</template>
