<script setup lang="ts">
/**
 * The bell: the true unread count, and a popover with the latest
 * notifications (repeats collapsed), All / Unread, mark all read, and a link
 * to the Notifications page for the rest.
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Bell, BellOff, CheckCheck, PartyPopper } from '@lucide/vue'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Button } from '@/components/ui/button'
import NotificationItem from '@/components/notifications/NotificationItem.vue'
import { useNotificationStore } from '@/stores/notification'
import { useAuthStore } from '@/stores/auth'
import { useWebSocket } from '@/services/websocket'
import { collapseRepeats, type CollapsedNotification } from '@/lib/notifications'
import type { WSNotificationPayload } from '@/types'
import { useI18n } from 'vue-i18n'

const notifStore = useNotificationStore()
const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const { t } = useI18n()

const open = ref(false)
const view = ref<'all' | 'unread'>('all')

onMounted(() => {
    notifStore.fetchRecent()
})

// Any navigation (a link, the back button) closes the popover.
watch(() => route.fullPath, () => { open.value = false })

// Subscribe to real-time notifications for the authenticated user.
// The server automatically adds notifications:<user_id> to the WebSocket
// stream from JWT claims, so we only need to register the local handler.
const userId = auth.user?.id ?? ''
useWebSocket<WSNotificationPayload>(`notifications:${userId}`, (msg) => {
    notifStore.prependFromWS(msg.payload)
})

// SHOWN is how many entries the popover lists; the page has the rest.
const SHOWN = 8

const entries = computed(() => {
    const list = view.value === 'unread' ? notifStore.items.filter((n) => n.read_at === null) : notifStore.items
    return collapseRepeats(list).slice(0, SHOWN)
})

const badge = computed(() => (notifStore.unreadCount > 99 ? '99+' : String(notifStore.unreadCount)))

function onOpen(entry: CollapsedNotification, to: string): void {
    if (entry.unread) notifStore.markRead(entry.items.filter((n) => n.read_at === null).map((n) => n.id))
    open.value = false
    router.push(to)
}

function onMarkRead(entry: CollapsedNotification): void {
    notifStore.markRead(entry.items.filter((n) => n.read_at === null).map((n) => n.id))
}

function viewAll(): void {
    open.value = false
    router.push('/notifications')
}
</script>

<template>
    <Popover v-model:open="open">
        <PopoverTrigger as-child>
            <Button variant="ghost" size="icon" class="relative"
                :aria-label="notifStore.unreadCount > 0 ? t('notifications.ariaLabelUnread', { n: notifStore.unreadCount }) : t('notifications.ariaLabel')"
                data-testid="notification-bell">
                <Bell class="size-4" />
                <!-- Unread badge -->
                <span v-if="notifStore.unreadCount > 0" data-testid="notification-badge"
                    class="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-bold leading-none text-destructive-foreground tabular-nums dark:text-background ring-2 ring-background motion-safe:animate-in motion-safe:zoom-in-50">
                    {{ badge }}
                </span>
            </Button>
        </PopoverTrigger>

        <PopoverContent align="end" :side-offset="8" :collision-padding="8"
            class="flex max-h-[min(36rem,calc(100dvh-5rem))] w-[calc(100vw-1rem)] flex-col overflow-hidden rounded-xl p-0 shadow-xl sm:w-[26rem]">

            <!-- Header -->
            <div class="flex items-center gap-2 px-4 pt-3.5 pb-2">
                <h2 class="text-sm font-semibold">{{ t('notifications.title') }}</h2>
                <span v-if="notifStore.unreadCount > 0"
                    class="rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary-text tabular-nums">
                    {{ t('notifications.unreadCount', { n: notifStore.unreadCount }) }}
                </span>
                <Button v-if="notifStore.unreadCount > 0" variant="ghost" size="sm"
                    class="ml-auto h-7 gap-1.5 px-2 text-xs text-muted-foreground" data-testid="notification-mark-all"
                    @click="notifStore.markAllRead()">
                    <CheckCheck class="size-3.5" aria-hidden="true" />
                    {{ t('notifications.markAllRead') }}
                </Button>
            </div>

            <!-- All / Unread -->
            <div class="px-4 pb-2" role="group" :aria-label="t('notifications.show')">
                <div class="inline-flex rounded-lg bg-muted p-0.5 text-xs">
                    <button v-for="v in (['all', 'unread'] as const)" :key="v" type="button" :aria-pressed="view === v"
                        :data-testid="`notification-view-${v}`"
                        class="rounded-md px-3 py-1 font-medium text-muted-foreground transition-colors aria-pressed:bg-background aria-pressed:text-foreground aria-pressed:shadow-xs focus-visible:outline-2 focus-visible:outline-ring"
                        @click="view = v">
                        {{ t(`notifications.views.${v}`) }}
                    </button>
                </div>
            </div>

            <div class="border-t" />

            <!-- Loading -->
            <div v-if="notifStore.loading && notifStore.items.length === 0" class="space-y-3 p-4" aria-busy="true">
                <div v-for="i in 3" :key="i" class="flex gap-3">
                    <div class="size-8 shrink-0 animate-pulse rounded-full bg-muted" />
                    <div class="flex-1 space-y-2">
                        <div class="h-3.5 w-2/3 animate-pulse rounded bg-muted" />
                        <div class="h-3 w-full animate-pulse rounded bg-muted" />
                    </div>
                </div>
                <span class="sr-only">{{ t('notifications.loading') }}</span>
            </div>

            <!-- Empty -->
            <div v-else-if="entries.length === 0" class="flex flex-col items-center gap-2 px-6 py-10 text-center"
                data-testid="notification-empty">
                <span class="flex size-12 items-center justify-center rounded-full bg-muted">
                    <component :is="view === 'unread' ? PartyPopper : BellOff" class="size-5 text-muted-foreground"
                        aria-hidden="true" />
                </span>
                <p class="text-sm font-medium">
                    {{ view === 'unread' ? t('notifications.caughtUp') : t('notifications.empty') }}
                </p>
                <p class="max-w-64 text-xs text-muted-foreground">
                    {{ view === 'unread' ? t('notifications.caughtUpHint') : t('notifications.emptyHint') }}
                </p>
            </div>

            <!-- List -->
            <div v-else class="flex-1 overflow-y-auto overscroll-contain p-1.5">
                <NotificationItem v-for="e in entries" :key="e.head.id" :entry="e" compact @open="onOpen"
                    @mark-read="onMarkRead" />
            </div>

            <!-- Footer -->
            <div class="border-t bg-muted/30 p-1.5">
                <Button variant="ghost" size="sm" class="w-full text-xs font-medium" data-testid="notification-view-all"
                    @click="viewAll">
                    {{ t('notifications.viewAll') }}
                    <span v-if="notifStore.total > 0" class="text-muted-foreground tabular-nums">({{ notifStore.total }})</span>
                </Button>
            </div>
        </PopoverContent>
    </Popover>
</template>
