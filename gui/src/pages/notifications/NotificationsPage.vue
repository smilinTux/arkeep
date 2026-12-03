<script setup lang="ts">
/**
 * Notifications page: every in-app notification, newest first, with repeats
 * collapsed. Filters (unread, severity, object type) and the grouping (by
 * day, severity or object) live in the URL, so a view can be linked.
 * Severity and object type filter on the server by event type.
 */
import { computed, onMounted, ref, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
    Bell,
    BellOff,
    CheckCheck,
    ClipboardList,
    HardDrive,
    ListFilter,
    PartyPopper,
    Server,
    Settings,
    Shield,
    X,
} from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import NotificationItem from '@/components/notifications/NotificationItem.vue'
import StatusDot from '@/components/shared/StatusDot.vue'
import { useNow } from '@/composables/useNow'
import { formatLongDate } from '@/lib/format'
import {
    collapseRepeats,
    dayKey,
    describeNotification,
    RESOURCES,
    SEVERITY_FILTERS,
    SEVERITY_ORDER,
    typeFilter,
    type CollapsedNotification,
    type NotificationResource,
} from '@/lib/notifications'
import type { Status } from '@/lib/status'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useNotificationStore, type ListNotificationsResponse } from '@/stores/notification'
import type { ApiResponse, Notification } from '@/types'

type GroupBy = 'day' | 'severity' | 'object'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const notifStore = useNotificationStore()
const now = useNow()

const PAGE_SIZE = 50

const RESOURCE_ICONS: Record<NotificationResource, Component> = {
    job: ClipboardList,
    policy: Shield,
    destination: HardDrive,
    agent: Server,
}

// ─── Filters, read from and written to the URL ──────────────────────────────

function listParam<T extends string>(name: string, allowed: readonly T[]): T[] {
    const raw = route.query[name]
    const value = typeof raw === 'string' ? raw : ''
    return value.split(',').filter((v): v is T => (allowed as readonly string[]).includes(v))
}

const unreadOnly = computed(() => route.query.view === 'unread')
const severities = computed(() => listParam<Status>('severity', SEVERITY_FILTERS))
const resources = computed(() => listParam<NotificationResource>('object', RESOURCES))
const groupBy = computed<GroupBy>(() => {
    const g = route.query.group
    return g === 'severity' || g === 'object' ? g : 'day'
})
const filtered = computed(() => severities.value.length > 0 || resources.value.length > 0)

function setQuery(patch: Record<string, string | undefined>): void {
    const query: Record<string, string> = {}
    for (const [k, v] of Object.entries({ ...route.query, ...patch })) {
        if (typeof v === 'string' && v !== '') query[k] = v
    }
    router.replace({ query })
}

function toggle<T extends string>(name: string, list: readonly T[], value: T): void {
    const next = list.includes(value) ? list.filter((v) => v !== value) : [...list, value]
    setQuery({ [name]: next.join(',') || undefined })
}

function clearFilters(): void {
    setQuery({ severity: undefined, object: undefined })
}

// ─── Data ───────────────────────────────────────────────────────────────────

const items = ref<Notification[]>([])
const total = ref(0)
const loading = ref(true)
const loadingMore = ref(false)
const error = ref<string | null>(null)
let requestId = 0

function url(offset: number): string | null {
    const params = new URLSearchParams({ limit: String(PAGE_SIZE), offset: String(offset) })
    if (unreadOnly.value) params.set('unread', 'true')
    const types = typeFilter(severities.value, resources.value)
    // The chosen severity and object type have no event in common.
    if (types && types.length === 0) return null
    if (types) params.set('type', types.join(','))
    return `/api/v1/notifications?${params}`
}

async function load(more = false): Promise<void> {
    const id = ++requestId
    const target = url(more ? items.value.length : 0)
    if (more) loadingMore.value = true
    else loading.value = true
    error.value = null
    try {
        if (!target) {
            items.value = []
            total.value = 0
            return
        }
        const res = await api<ApiResponse<ListNotificationsResponse>>(target)
        if (id !== requestId) return
        const page = res.data.items ?? []
        items.value = more ? [...items.value, ...page.filter((n) => !items.value.some((x) => x.id === n.id))] : page
        total.value = res.data.total ?? 0
        if (typeof res.data.unread === 'number') notifStore.unreadCount = res.data.unread
    } catch (e) {
        if (id === requestId) error.value = apiErrorMessage(e, t('notifications.page.loadFailed'))
    } finally {
        if (id === requestId) {
            loading.value = false
            loadingMore.value = false
        }
    }
}

onMounted(() => load())
watch(() => [unreadOnly.value, severities.value.join(), resources.value.join()], () => load())

// A notification pushed over the WebSocket (the bell's subscription) shows
// here too: reload the first page.
watch(() => notifStore.items[0]?.id, (id, old) => {
    if (id && old && id !== old && !loadingMore.value) load()
})

// ─── Grouping ───────────────────────────────────────────────────────────────

interface Group {
    key: string
    heading: string
    status?: Status
    icon?: Component
    entries: CollapsedNotification[]
}

const SEVERITY_HEADINGS: Record<Status, string> = {
    failing: 'notifications.severity.failing',
    stale: 'notifications.severity.stale',
    warning: 'notifications.severity.warning',
    healthy: 'notifications.severity.healthy',
    running: 'notifications.severity.idle',
    idle: 'notifications.severity.idle',
}

function dayHeading(key: number): string {
    const today = dayKey(new Date(now.value).toISOString())
    const yesterday = new Date(today)
    yesterday.setDate(yesterday.getDate() - 1)
    if (key === today) return t('notifications.page.today')
    if (key === yesterday.getTime()) return t('notifications.page.yesterday')
    return formatLongDate(key)
}

const groups = computed<Group[]>(() => {
    // The locale is read so a language change re-renders the headings.
    void locale.value
    const entries = collapseRepeats(items.value)
    const map = new Map<string, Group>()
    const add = (key: string, make: () => Omit<Group, 'entries' | 'key'>, entry: CollapsedNotification) => {
        let g = map.get(key)
        if (!g) {
            g = { key, ...make(), entries: [] }
            map.set(key, g)
        }
        g.entries.push(entry)
    }
    for (const e of entries) {
        const v = describeNotification(e.head)
        if (groupBy.value === 'severity') {
            add(v.status, () => ({ heading: t(SEVERITY_HEADINGS[v.status]), status: v.status }), e)
        } else if (groupBy.value === 'object') {
            add(v.objectKey, () => ({
                heading: v.objectName || e.head.title,
                icon: RESOURCE_ICONS[v.resource],
            }), e)
        } else {
            const day = dayKey(e.head.created_at)
            add(String(day), () => ({ heading: dayHeading(day) }), e)
        }
    }
    const list = [...map.values()]
    if (groupBy.value === 'severity') {
        list.sort((a, b) => SEVERITY_ORDER.indexOf(a.status!) - SEVERITY_ORDER.indexOf(b.status!))
    }
    return list
})

const shownCount = computed(() => items.value.length)
const hasMore = computed(() => items.value.length < total.value)

// ─── Actions ────────────────────────────────────────────────────────────────

function unreadIds(entry: CollapsedNotification): string[] {
    return entry.items.filter((n) => n.read_at === null).map((n) => n.id)
}

function markLocal(ids: string[]): void {
    const at = new Date().toISOString()
    for (const n of items.value) if (ids.includes(n.id) && n.read_at === null) n.read_at = at
}

async function markRead(entry: CollapsedNotification): Promise<void> {
    const ids = unreadIds(entry)
    if (ids.length === 0) return
    if (await notifStore.markRead(ids)) {
        markLocal(ids)
        if (unreadOnly.value) items.value = items.value.filter((n) => !ids.includes(n.id))
    }
}

async function open(entry: CollapsedNotification, to: string): Promise<void> {
    const ids = unreadIds(entry)
    if (ids.length > 0 && await notifStore.markRead(ids)) markLocal(ids)
    router.push(to)
}

async function markAllRead(): Promise<void> {
    if (await notifStore.markAllRead()) {
        if (unreadOnly.value) {
            items.value = []
            total.value = 0
        } else {
            markLocal(items.value.map((n) => n.id))
        }
    }
}

const SEGMENT = 'rounded-md px-3 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground aria-pressed:bg-background aria-pressed:text-foreground aria-pressed:shadow-xs focus-visible:outline-2 focus-visible:outline-ring'
const CHIP = 'inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground aria-pressed:border-primary/40 aria-pressed:bg-primary/10 aria-pressed:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
</script>

<template>
    <div class="mx-auto flex w-full max-w-4xl flex-col gap-6 p-4 sm:p-6">
        <!-- Header -->
        <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="min-w-0">
                <h1 class="text-2xl font-semibold tracking-tight">{{ t('notifications.page.title') }}</h1>
                <p class="mt-1 text-sm text-muted-foreground">{{ t('notifications.page.subtitle') }}</p>
            </div>
            <div class="flex items-center gap-2">
                <Button v-if="auth.isAdmin" variant="ghost" size="sm" as-child class="text-muted-foreground">
                    <RouterLink to="/settings/notifications">
                        <Settings class="size-4" aria-hidden="true" />
                        <span class="hidden sm:inline">{{ t('notifications.page.settings') }}</span>
                        <span class="sr-only sm:hidden">{{ t('notifications.page.settings') }}</span>
                    </RouterLink>
                </Button>
                <Button variant="outline" size="sm" :disabled="notifStore.unreadCount === 0"
                    data-testid="page-mark-all" @click="markAllRead">
                    <CheckCheck class="size-4" aria-hidden="true" />
                    {{ t('notifications.markAllRead') }}
                </Button>
            </div>
        </div>

        <!-- Filters -->
        <div class="flex flex-col gap-3 rounded-xl border bg-card p-3 sm:p-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
                <div class="inline-flex rounded-lg bg-muted p-0.5" role="group" :aria-label="t('notifications.show')">
                    <button type="button" :aria-pressed="!unreadOnly" :class="SEGMENT" data-testid="page-view-all"
                        @click="setQuery({ view: undefined })">
                        {{ t('notifications.views.all') }}
                    </button>
                    <button type="button" :aria-pressed="unreadOnly" :class="SEGMENT" data-testid="page-view-unread"
                        @click="setQuery({ view: 'unread' })">
                        {{ t('notifications.views.unread') }}
                        <span v-if="notifStore.unreadCount > 0" class="ml-1 tabular-nums text-primary-text">{{ notifStore.unreadCount }}</span>
                    </button>
                </div>
                <div class="flex items-center gap-2">
                    <span class="text-xs text-muted-foreground">{{ t('notifications.page.groupBy') }}</span>
                    <div class="inline-flex rounded-lg bg-muted p-0.5" role="group" :aria-label="t('notifications.page.groupBy')">
                        <button v-for="g in (['day', 'severity', 'object'] as const)" :key="g" type="button"
                            :aria-pressed="groupBy === g" :class="SEGMENT" :data-testid="`page-group-${g}`"
                            @click="setQuery({ group: g === 'day' ? undefined : g })">
                            {{ t(`notifications.page.group.${g}`) }}
                        </button>
                    </div>
                </div>
            </div>
            <div class="flex flex-wrap items-center gap-2">
                <ListFilter class="size-4 text-muted-foreground" aria-hidden="true" />
                <button v-for="s in SEVERITY_FILTERS" :key="s" type="button" :aria-pressed="severities.includes(s)"
                    :class="CHIP" :data-testid="`page-severity-${s}`" @click="toggle('severity', severities, s)">
                    <StatusDot :status="s" decorative />
                    {{ t(SEVERITY_HEADINGS[s]) }}
                </button>
                <span class="mx-1 hidden h-5 w-px bg-border sm:block" aria-hidden="true" />
                <button v-for="r in RESOURCES" :key="r" type="button" :aria-pressed="resources.includes(r)"
                    :class="CHIP" :data-testid="`page-object-${r}`" @click="toggle('object', resources, r)">
                    <component :is="RESOURCE_ICONS[r]" class="size-3.5" aria-hidden="true" />
                    {{ t(`notifications.resources.${r}`) }}
                </button>
                <button v-if="filtered" type="button"
                    class="inline-flex h-8 items-center gap-1 rounded-full px-2 text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                    data-testid="page-clear" @click="clearFilters">
                    <X class="size-3.5" aria-hidden="true" />
                    {{ t('notifications.page.clearFilters') }}
                </button>
            </div>
        </div>

        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Loading -->
        <div v-if="loading" class="space-y-4" aria-busy="true">
            <div v-for="i in 5" :key="i" class="flex gap-3 px-3">
                <div class="size-8 shrink-0 animate-pulse rounded-full bg-muted" />
                <div class="flex-1 space-y-2">
                    <div class="h-4 w-1/2 animate-pulse rounded bg-muted" />
                    <div class="h-3 w-5/6 animate-pulse rounded bg-muted" />
                </div>
            </div>
            <span class="sr-only">{{ t('notifications.loading') }}</span>
        </div>

        <!-- Empty -->
        <div v-else-if="items.length === 0 && !error"
            class="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-16 text-center"
            data-testid="page-empty">
            <span class="flex size-14 items-center justify-center rounded-full bg-muted">
                <component :is="filtered ? ListFilter : unreadOnly ? PartyPopper : BellOff" class="size-6 text-muted-foreground"
                    aria-hidden="true" />
            </span>
            <div class="space-y-1">
                <p class="font-medium">
                    {{ filtered ? t('notifications.page.noMatch') : unreadOnly ? t('notifications.caughtUp') : t('notifications.empty') }}
                </p>
                <p class="mx-auto max-w-md text-sm text-muted-foreground">
                    {{ filtered ? t('notifications.page.noMatchHint') : unreadOnly ? t('notifications.caughtUpHint') : t('notifications.page.emptyHint') }}
                </p>
            </div>
            <Button v-if="filtered" variant="outline" size="sm" @click="clearFilters">{{ t('notifications.page.clearFilters') }}</Button>
            <Button v-else-if="!unreadOnly && auth.isAdmin" variant="outline" size="sm" as-child>
                <RouterLink to="/settings/notifications">{{ t('notifications.page.settings') }}</RouterLink>
            </Button>
        </div>

        <!-- List -->
        <template v-else-if="items.length > 0">
            <p class="-mb-3 text-xs text-muted-foreground" aria-live="polite">
                {{ t('notifications.page.count', { shown: shownCount, total }) }}
            </p>
            <section v-for="g in groups" :key="g.key" class="space-y-1" data-testid="page-group-section">
                <h2 class="sticky top-0 z-10 -mx-1 flex items-center gap-2 bg-background/90 px-1 py-2 text-xs font-semibold text-muted-foreground backdrop-blur supports-[backdrop-filter]:bg-background/75">
                    <StatusDot v-if="g.status" :status="g.status" decorative />
                    <component :is="g.icon" v-else-if="g.icon" class="size-3.5" aria-hidden="true" />
                    <span class="truncate">{{ g.heading }}</span>
                    <span class="font-normal tabular-nums">{{ g.entries.reduce((n, e) => n + e.items.length, 0) }}</span>
                </h2>
                <div class="rounded-xl border bg-card p-1 sm:p-1.5">
                    <NotificationItem v-for="e in g.entries" :key="e.head.id" :entry="e"
                        class="motion-safe:animate-in motion-safe:fade-in-0" @open="open" @mark-read="markRead" />
                </div>
            </section>
            <div v-if="hasMore" class="flex justify-center">
                <Button variant="outline" :disabled="loadingMore" data-testid="page-load-more" @click="load(true)">
                    <Bell class="size-4" aria-hidden="true" />
                    {{ loadingMore ? t('notifications.loading') : t('notifications.page.loadMore') }}
                </Button>
            </div>
        </template>
    </div>
</template>
