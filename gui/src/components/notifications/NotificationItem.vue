<script setup lang="ts">
/**
 * One notification, or a run of the same event collapsed into one ("3
 * times"): a severity icon, the server's title and body (timestamps shown in
 * the reader's locale), when it happened, and links to the objects it is
 * about. Used by the bell and the Notifications page.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ClipboardList, HardDrive, Server, Shield } from '@lucide/vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { describeNotification, humanizeBody, type CollapsedNotification, type NotificationResource } from '@/lib/notifications'
import type { Status } from '@/lib/status'
import { cn } from '@/lib/utils'

const props = defineProps<{
    entry: CollapsedNotification
    /** Denser layout with a two-line body, for the bell. */
    compact?: boolean
}>()

const emit = defineEmits<{
    /** The user followed a link of the notification (to: its route path). */
    open: [entry: CollapsedNotification, to: string]
    markRead: [entry: CollapsedNotification]
}>()

const { t, locale } = useI18n()

// Literal class names so Tailwind generates them.
const TONE: Record<Status, string> = {
    healthy: 'bg-status-healthy-soft text-status-healthy',
    warning: 'bg-status-warning-soft text-status-warning',
    failing: 'bg-status-failing-soft text-status-failing',
    stale: 'bg-status-stale-soft text-status-stale',
    running: 'bg-status-running-soft text-status-running',
    idle: 'bg-status-idle-soft text-status-idle',
}

const RESOURCE_ICONS: Record<NotificationResource, typeof Server> = {
    job: ClipboardList,
    policy: Shield,
    destination: HardDrive,
    agent: Server,
}

const view = computed(() => describeNotification(props.entry.head))
const count = computed(() => props.entry.items.length)
// The locale is read so a language change re-renders the dates.
const body = computed(() => (locale.value, humanizeBody(props.entry.head.body)))
const primary = computed(() => view.value.links[0])

function linkLabel(resource: NotificationResource, name: string): string {
    return name || t(`notifications.resource.${resource}`)
}
</script>

<template>
    <article :class="cn('group/notif relative flex gap-3 rounded-lg px-3 transition-colors hover:bg-accent/50',
        compact ? 'py-2.5' : 'py-3', entry.unread && 'bg-primary/[0.035] dark:bg-primary/[0.06]')"
        :data-testid="`notification-${entry.head.id}`" :data-unread="entry.unread || undefined">
        <span :class="cn('mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full', TONE[view.status])"
            :data-status="view.status">
            <component :is="view.icon" class="size-4" aria-hidden="true" />
        </span>

        <div class="min-w-0 flex-1">
            <div class="flex items-start gap-2">
                <component :is="primary ? 'a' : 'span'" :href="primary?.to"
                    :class="cn('text-sm leading-snug [overflow-wrap:anywhere]', entry.unread ? 'font-semibold' : 'font-medium text-foreground/80',
                        primary && 'rounded-sm hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring')"
                    data-testid="notification-title"
                    @click.prevent="primary && emit('open', entry, primary.to)">
                    {{ entry.head.title }}
                </component>
                <span v-if="count > 1"
                    class="mt-px shrink-0 rounded-full bg-muted px-1.5 text-[11px] font-medium leading-4 text-muted-foreground tabular-nums"
                    data-testid="notification-count">
                    {{ t('notifications.repeated', { n: count }) }}
                </span>
            </div>
            <p :class="cn('mt-0.5 text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]', compact && 'line-clamp-2')">
                {{ body }}
            </p>
            <div class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                <TimeAgo :value="entry.head.created_at" class="tabular-nums" />
                <a v-for="link in view.links" :key="link.to" :href="link.to"
                    class="inline-flex max-w-full items-center gap-1 rounded-sm font-medium text-foreground/70 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                    data-testid="notification-link" @click.prevent="emit('open', entry, link.to)">
                    <component :is="RESOURCE_ICONS[link.resource]" class="size-3.5 shrink-0" aria-hidden="true" />
                    <span class="sr-only">{{ t(`notifications.resource.${link.resource}`) }}:</span>
                    <span class="truncate">{{ linkLabel(link.resource, link.name) }}</span>
                </a>
            </div>
        </div>

        <div class="flex shrink-0 flex-col items-end gap-2">
            <span v-if="entry.unread" class="mt-2 size-2 rounded-full bg-primary" aria-hidden="true" />
            <span v-if="entry.unread" class="sr-only">{{ t('notifications.unread') }}</span>
            <button v-if="entry.unread" type="button" :title="t('notifications.markRead')"
                class="flex size-7 items-center justify-center rounded-md text-muted-foreground opacity-100 transition-opacity hover:bg-background hover:text-foreground focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-ring sm:opacity-0 sm:group-hover/notif:opacity-100"
                data-testid="notification-mark-read" @click="emit('markRead', entry)">
                <Check class="size-4" aria-hidden="true" />
                <span class="sr-only">{{ t('notifications.markRead') }}</span>
            </button>
        </div>
    </article>
</template>
