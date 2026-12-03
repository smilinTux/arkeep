<script setup lang="ts">
/**
 * CommandPalette (Ctrl+K / Cmd+K): one search box that jumps to any page,
 * agent, policy, destination, snapshot or recent job, and runs the common
 * actions ("Run backup now", "Run integrity check", "New policy", theme and
 * language). Lists load when the palette opens, from the same endpoints as
 * the list pages; nothing is fetched while it is closed.
 */
import { computed, defineAsyncComponent, nextTick, ref, shallowRef, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
    Archive,
    ArrowRight,
    Bell,
    ClipboardList,
    CornerDownLeft,
    HardDrive,
    History,
    Keyboard,
    Languages,
    LayoutDashboard,
    LoaderCircle,
    LogOut,
    Moon,
    Play,
    Plus,
    Rocket,
    ScrollText,
    Server,
    Settings,
    Shield,
    ShieldCheck,
    Sun,
    User,
    Users,
} from '@lucide/vue'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import {
    Command,
    CommandEmpty,
    CommandGroup,
    CommandInput,
    CommandItem,
    CommandList,
    CommandShortcut,
} from '@/components/ui/command'
import { Kbd, KbdGroup } from '@/components/ui/kbd'
import StatusDot from '@/components/shared/StatusDot.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useCommandPalette, readRecent, rememberRecent, type RecentEntry, type RecentKind } from '@/composables/useCommandPalette'
import { useAddAgent } from '@/composables/useAddAgent'
import { useTheme } from '@/composables/useTheme'
import { rankGroups } from '@/lib/commandSearch'
import { useOnboardingDismissal } from '@/lib/onboarding'
import { keyLabel, shortcutForPath } from '@/lib/shortcuts'
import { agentStatus, checkStatus, jobStatus, type Status } from '@/lib/status'
import { jobTypeLabel, statusLabel } from '@/lib/jobUtils'
import { LOCALE_LABELS, SUPPORTED_LOCALES, setLocale, type AppLocale } from '@/i18n'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { Agent, ApiResponse, Destination, Job, PaginatedResponse, Policy, Snapshot, TriggerResponse } from '@/types'

// The sheets are big and rarely opened from here: load them on first use.
const PolicySheet = defineAsyncComponent(() => import('@/components/policies/PolicySheet.vue'))
const DestinationSheet = defineAsyncComponent(() => import('@/components/destinations/DestinationSheet.vue'))

type ItemKind = RecentKind | 'action'

interface PaletteItem {
    /** Unique across the palette: kind and object id. */
    id: string
    kind: ItemKind
    label: string
    keywords?: string[]
    /** Secondary text after the label. */
    hint?: string
    icon: Component
    status?: Status
    statusLabel?: string
    /** A timestamp shown as relative time on the right. */
    time?: string | null
    /** Keys of the shortcut that does the same, shown on the right. */
    keys?: readonly string[]
    /** Route path to open. */
    to?: string
    /** Action to run instead of opening a route. */
    run?: () => Promise<void> | void
}

const { t, locale } = useI18n()
const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const { paletteOpen, openShortcuts } = useCommandPalette()
const { isDark, cycle } = useTheme()

const query = ref('')
const recent = ref<RecentEntry[]>([])
const command = ref<{ highlightFirstItem: () => void } | null>(null)

const agents = shallowRef<Agent[]>([])
const policies = shallowRef<Policy[]>([])
const destinations = shallowRef<Destination[]>([])
const snapshots = shallowRef<Snapshot[]>([])
const jobs = shallowRef<Job[]>([])
const loading = ref(false)
let loadedAt = 0

// Set while an action runs: its item shows a spinner, others wait.
const runningId = ref<string | null>(null)
const actionError = ref<string | null>(null)
const createSheet = ref<'policy' | 'destination' | null>(null)

// LIST_LIMIT is the most a list endpoint returns in one page.
const LIST_LIMIT = 100
// RELOAD_AFTER_MS: reopening the palette within this time reuses the lists.
const RELOAD_AFTER_MS = 30_000

async function list<T>(url: string): Promise<T[]> {
    const res = await api<ApiResponse<PaginatedResponse<T>>>(url)
    return res.data.items ?? []
}

async function load(): Promise<void> {
    if (Date.now() - loadedAt < RELOAD_AFTER_MS) return
    loading.value = true
    // Each list is independent: one failing leaves the others (and the
    // pages and actions, which need nothing) usable.
    const [a, p, d, s, j] = await Promise.allSettled([
        list<Agent>(`/api/v1/agents?limit=${LIST_LIMIT}`),
        list<Policy>(`/api/v1/policies?limit=${LIST_LIMIT}`),
        list<Destination>(`/api/v1/destinations?limit=${LIST_LIMIT}`),
        auth.isAdmin ? list<Snapshot>(`/api/v1/snapshots?limit=50`) : Promise.resolve([]),
        list<Job>(`/api/v1/jobs?limit=10`),
    ])
    if (a.status === 'fulfilled') agents.value = a.value
    if (p.status === 'fulfilled') policies.value = p.value
    if (d.status === 'fulfilled') destinations.value = d.value
    if (s.status === 'fulfilled') snapshots.value = s.value
    if (j.status === 'fulfilled') jobs.value = j.value
    loading.value = false
    loadedAt = Date.now()
    await nextTick()
    command.value?.highlightFirstItem()
}

watch(paletteOpen, (open) => {
    if (open) {
        query.value = ''
        actionError.value = null
        recent.value = readRecent()
        load()
        nextTick(() => command.value?.highlightFirstItem())
    }
})

// Any navigation (a link, the back button) closes the palette.
watch(() => route.fullPath, () => { paletteOpen.value = false })

// ─── Items ──────────────────────────────────────────────────────────────────

interface PageDef { path: string; label: string; icon: Component; adminOnly?: boolean; keywords?: string[] }

const PAGES: PageDef[] = [
    { path: '/dashboard', label: 'nav.dashboard', icon: LayoutDashboard },
    { path: '/agents', label: 'nav.agents', icon: Server },
    { path: '/policies', label: 'nav.policies', icon: Shield },
    { path: '/destinations', label: 'nav.destinations', icon: HardDrive },
    { path: '/snapshots', label: 'nav.snapshots', icon: Archive },
    { path: '/jobs', label: 'nav.jobs', icon: ClipboardList },
    { path: '/notifications', label: 'nav.notifications', icon: Bell, keywords: ['alerts'] },
    { path: '/users', label: 'nav.users', icon: Users, adminOnly: true },
    { path: '/settings/oidc', label: 'nav.openidConnect', icon: Settings, adminOnly: true, keywords: ['sso', 'oidc'] },
    { path: '/settings/smtp', label: 'nav.smtp', icon: Settings, adminOnly: true, keywords: ['email', 'mail'] },
    { path: '/settings/notifications', label: 'notifications.page.settings', icon: Settings, adminOnly: true },
    { path: '/settings/logs', label: 'nav.logRetention', icon: Settings, adminOnly: true },
    { path: '/settings/jobs-queue', label: 'nav.jobQueue', icon: Settings, adminOnly: true },
    { path: '/settings/snapshot-sync', label: 'nav.snapshotSync', icon: Settings, adminOnly: true },
    { path: '/settings/api-tokens', label: 'nav.apiTokens', icon: Settings, adminOnly: true },
    { path: '/audit', label: 'nav.auditLog', icon: ScrollText, adminOnly: true },
    { path: '/profile', label: 'nav.profile', icon: User },
]

const pageItems = computed<PaletteItem[]>(() => {
    // Settings pages are found by "settings" too.
    const settings = t('nav.settings')
    return PAGES.filter((p) => !p.adminOnly || auth.isAdmin).map((p) => ({
        id: `page:${p.path}`,
        kind: 'page',
        label: t(p.label),
        hint: p.path.startsWith('/settings/') ? settings : undefined,
        keywords: [...(p.keywords ?? []), ...(p.path.startsWith('/settings/') ? [settings] : [])],
        icon: p.icon,
        keys: shortcutForPath(p.path)?.keys,
        to: p.path,
    }))
})

const agentItems = computed<PaletteItem[]>(() => agents.value.map((a) => ({
    id: `agent:${a.id}`,
    kind: 'agent',
    label: a.name,
    hint: a.hostname && a.hostname !== a.name ? a.hostname : a.os,
    keywords: [a.hostname, a.os],
    icon: Server,
    status: agentStatus(a.status),
    statusLabel: t(`agents.status.${a.status}`),
    to: `/agents/${a.id}`,
})))

function policyStatus(p: Policy): { status: Status; label: string } | undefined {
    if (!p.enabled) return { status: 'idle', label: t('common.disabled') }
    const last = p.recent_jobs?.[0]
    return last ? { status: jobStatus(last.status), label: statusLabel(last.status) } : undefined
}

const policyItems = computed<PaletteItem[]>(() => policies.value.map((p) => {
    const s = policyStatus(p)
    return {
        id: `policy:${p.id}`,
        kind: 'policy',
        label: p.name,
        hint: p.agent_name,
        keywords: [p.agent_name, ...p.destinations.map((d) => d.destination_name)],
        icon: Shield,
        status: s?.status,
        statusLabel: s?.label,
        to: `/policies/${p.id}`,
    }
}))

function destinationTypeLabel(type: string): string {
    return t(`destinations.type.${type}`)
}

const destinationItems = computed<PaletteItem[]>(() => destinations.value.map((d) => {
    const checked = d.last_check_status !== ''
    return {
        id: `destination:${d.id}`,
        kind: 'destination',
        label: d.name,
        hint: destinationTypeLabel(d.type),
        keywords: [d.type, destinationTypeLabel(d.type)],
        icon: HardDrive,
        status: checked ? checkStatus(d.last_check_status) : undefined,
        statusLabel: checked ? t('commandPalette.lastCheck', { status: statusLabel(d.last_check_status) }) : undefined,
        to: `/destinations/${d.id}`,
    }
}))

const snapshotItems = computed<PaletteItem[]>(() => snapshots.value.map((s) => ({
    id: `snapshot:${s.id}`,
    kind: 'snapshot',
    label: s.policy_name || s.hostname || s.restic_snapshot_id.slice(0, 8),
    hint: [s.agent_name, s.destination_name, s.restic_snapshot_id.slice(0, 8)].filter(Boolean).join(' · '),
    keywords: [s.restic_snapshot_id.slice(0, 8), s.agent_name, s.destination_name, s.hostname],
    icon: Archive,
    time: s.created_at,
    to: `/snapshots/${s.id}`,
})))

const jobItems = computed<PaletteItem[]>(() => jobs.value.map((j) => ({
    id: `job:${j.id}`,
    kind: 'job',
    label: j.policy_name || jobTypeLabel(j.type),
    hint: [jobTypeLabel(j.type), j.agent_name].filter(Boolean).join(' · '),
    keywords: [jobTypeLabel(j.type), j.agent_name, statusLabel(j.status)],
    icon: ClipboardList,
    status: jobStatus(j.status),
    statusLabel: statusLabel(j.status),
    time: j.created_at,
    to: `/jobs/${j.id}`,
})))

// Actions on one object are offered only once something is typed, so the
// opening list stays short.
const objectActionItems = computed<PaletteItem[]>(() => {
    if (!auth.isAdmin) return []
    const runs: PaletteItem[] = policies.value.filter((p) => p.enabled).map((p) => ({
        id: `action:run:${p.id}`,
        kind: 'action',
        label: t('commandPalette.runPolicy', { name: p.name }),
        hint: p.agent_name,
        keywords: [p.name, p.agent_name],
        icon: Play,
        run: () => trigger(`action:run:${p.id}`, `/api/v1/policies/${p.id}/trigger`, t('policies.triggerFailed', { name: p.name })),
    }))
    // A check needs the destination's maintenance agent.
    const checks: PaletteItem[] = destinations.value.filter((d) => d.retention_agent_id).map((d) => ({
        id: `action:check:${d.id}`,
        kind: 'action',
        label: t('commandPalette.checkDestination', { name: d.name }),
        hint: destinationTypeLabel(d.type),
        keywords: [d.name, t('commandPalette.testKeyword')],
        icon: ShieldCheck,
        run: () => trigger(`action:check:${d.id}`, `/api/v1/destinations/${d.id}/trigger-check`, t('destinationDetail.triggerCheckFailed')),
    }))
    return [...runs, ...checks]
})

const onboarding = useOnboardingDismissal()
const { openAddAgent } = useAddAgent()

const generalActionItems = computed<PaletteItem[]>(() => {
    const items: PaletteItem[] = []
    if (auth.isAdmin) {
        items.push(
            { id: 'action:new-policy', kind: 'action', label: t('commandPalette.newPolicy'), icon: Plus, keywords: [t('nav.policies')], run: () => openSheet('policy') },
            { id: 'action:new-destination', kind: 'action', label: t('commandPalette.newDestination'), icon: Plus, keywords: [t('nav.destinations')], run: () => openSheet('destination') },
            { id: 'action:add-agent', kind: 'action', label: t('commandPalette.addAgent'), icon: Plus, keywords: [t('nav.agents'), 'install', 'enroll'], run: () => { close(); openAddAgent() } },
        )
        // The dashboard's getting-started checklist, once hidden.
        if (onboarding.dismissed.value) {
            items.push({
                id: 'action:onboarding',
                kind: 'action',
                label: t('commandPalette.showOnboarding'),
                keywords: [t('onboarding.title'), 'onboarding', 'setup'],
                icon: Rocket,
                run: () => { onboarding.show(); close(); router.push('/') },
            })
        }
    }
    items.push({
        id: 'action:theme',
        kind: 'action',
        label: isDark.value ? t('commandPalette.lightTheme') : t('commandPalette.darkTheme'),
        keywords: [t('commandPalette.themeKeyword')],
        icon: isDark.value ? Sun : Moon,
        run: () => { cycle(); close() },
    })
    for (const code of SUPPORTED_LOCALES) {
        if (code === locale.value) continue
        items.push({
            id: `action:locale:${code}`,
            kind: 'action',
            label: t('commandPalette.switchLanguage', { language: LOCALE_LABELS[code as AppLocale] }),
            keywords: [t('locale.label'), 'language'],
            icon: Languages,
            run: () => { setLocale(code as AppLocale); close() },
        })
    }
    items.push(
        { id: 'action:shortcuts', kind: 'action', label: t('commandPalette.showShortcuts'), keywords: ['keyboard', 'help'], icon: Keyboard, keys: ['?'], run: () => openShortcuts() },
        { id: 'action:logout', kind: 'action', label: t('commandPalette.signOut'), keywords: ['logout'], icon: LogOut, run: logout },
    )
    return items
})

const RECENT_ICONS: Record<RecentKind, Component> = {
    page: ArrowRight,
    agent: Server,
    policy: Shield,
    destination: HardDrive,
    snapshot: Archive,
    job: ClipboardList,
}

// A page is relabelled in the current language; other objects keep the name
// they had when opened.
const recentItems = computed<PaletteItem[]>(() => recent.value.map((r) => ({
    id: `recent:${r.id}`,
    kind: r.kind,
    label: r.kind === 'page' ? t(PAGES.find((p) => p.path === r.to)?.label ?? r.label) : r.label,
    hint: r.hint,
    icon: RECENT_ICONS[r.kind] ?? History,
    to: r.to,
})))

const GROUP_HEADINGS: Record<string, string> = {
    recent: 'commandPalette.groups.recent',
    pages: 'commandPalette.groups.pages',
    actions: 'commandPalette.groups.actions',
    agents: 'nav.agents',
    policies: 'nav.policies',
    destinations: 'nav.destinations',
    snapshots: 'nav.snapshots',
    jobs: 'commandPalette.groups.recentJobs',
}

const groups = computed(() => {
    const searching = query.value.trim() !== ''
    const all = searching
        ? [
            { id: 'pages', items: pageItems.value, limit: 6 },
            { id: 'agents', items: agentItems.value, limit: 5 },
            { id: 'policies', items: policyItems.value, limit: 5 },
            { id: 'destinations', items: destinationItems.value, limit: 5 },
            { id: 'actions', items: [...objectActionItems.value, ...generalActionItems.value], limit: 6 },
            { id: 'snapshots', items: snapshotItems.value, limit: 5 },
            { id: 'jobs', items: jobItems.value, limit: 5 },
        ]
        : [
            { id: 'recent', items: recentItems.value },
            { id: 'pages', items: pageItems.value.slice(0, 6) },
            { id: 'actions', items: generalActionItems.value },
        ]
    return rankGroups(all, query.value)
})

const resultCount = computed(() => groups.value.reduce((n, g) => n + g.items.length, 0))

// A new query highlights the best match (the filter input does it on typing;
// this covers results that arrive later).
watch(groups, () => nextTick(() => command.value?.highlightFirstItem()), { flush: 'post' })

// ─── Behaviour ──────────────────────────────────────────────────────────────

function close(): void {
    paletteOpen.value = false
}

async function select(item: PaletteItem): Promise<void> {
    if (runningId.value) return
    if (item.run) {
        await item.run()
        return
    }
    if (!item.to) return
    if (item.kind !== 'action') {
        const id = item.id.startsWith('recent:') ? item.id.slice('recent:'.length) : item.id
        recent.value = rememberRecent({ id, kind: item.kind, label: item.label, hint: item.hint, to: item.to })
    }
    close()
    router.push(item.to)
}

// trigger starts a job and opens it, so the user sees it run. The palette
// stays open on failure to show why.
async function trigger(id: string, url: string, fallback: string): Promise<void> {
    runningId.value = id
    actionError.value = null
    try {
        const res = await api<ApiResponse<TriggerResponse>>(url, { method: 'POST' })
        close()
        if (res.data?.job_id) router.push(`/jobs/${res.data.job_id}`)
    } catch (e) {
        actionError.value = apiErrorMessage(e, fallback)
    } finally {
        runningId.value = null
    }
}

function openSheet(kind: 'policy' | 'destination'): void {
    close()
    createSheet.value = kind
}

function onSheetSaved(kind: 'policy' | 'destination'): void {
    createSheet.value = null
    router.push(kind === 'policy' ? '/policies' : '/destinations')
}

async function logout(): Promise<void> {
    close()
    await auth.logout()
    router.push('/login')
}
</script>

<template>
    <Dialog v-model:open="paletteOpen">
        <DialogContent data-command-palette :show-close-button="false"
            class="top-3 max-w-[calc(100%-1.5rem)] translate-y-0 gap-0 overflow-hidden p-0 shadow-2xl sm:top-[12vh] sm:max-w-xl data-[state=open]:slide-in-from-top-2">
            <DialogTitle class="sr-only">{{ t('commandPalette.title') }}</DialogTitle>
            <DialogDescription class="sr-only">{{ t('commandPalette.description') }}</DialogDescription>
            <Command ref="command" class="rounded-lg">
                <CommandInput v-model="query" auto-focus :placeholder="t('commandPalette.placeholder')"
                    :aria-label="t('commandPalette.placeholder')" data-testid="palette-input">
                    <LoaderCircle v-if="loading" class="size-4 shrink-0 text-muted-foreground motion-safe:animate-spin"
                        aria-hidden="true" />
                    <button type="button"
                        class="shrink-0 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-ring sm:hidden"
                        @click="close">
                        {{ t('common.cancel') }}
                    </button>
                    <Kbd class="hidden sm:inline-flex">Esc</Kbd>
                </CommandInput>

                <p v-if="actionError" role="alert"
                    class="mx-2 mt-2 rounded-md border border-status-failing/25 bg-status-failing-soft px-3 py-2 text-sm text-status-failing">
                    {{ actionError }}
                </p>

                <CommandList class="max-h-[min(60vh,26rem)] sm:max-h-[min(55vh,26rem)]">
                    <CommandEmpty v-if="resultCount === 0" class="flex flex-col items-center gap-1 py-10">
                        <span class="font-medium">{{ loading ? t('commandPalette.loading') : t('commandPalette.noResults', { query }) }}</span>
                        <span v-if="!loading" class="text-xs text-muted-foreground">{{ t('commandPalette.noResultsHint') }}</span>
                    </CommandEmpty>

                    <CommandGroup v-for="group in groups" :key="group.id" :heading="t(GROUP_HEADINGS[group.id]!)"
                        :data-testid="`palette-group-${group.id}`">
                        <CommandItem v-for="item in group.items" :key="item.id" :value="item.id"
                            :disabled="runningId !== null && runningId !== item.id"
                            class="group/item motion-safe:transition-colors" :data-testid="`palette-item-${item.id}`"
                            @select="select(item)">
                            <span
                                class="flex size-7 shrink-0 items-center justify-center rounded-md border bg-background text-muted-foreground group-data-[highlighted]/item:border-primary/30 group-data-[highlighted]/item:text-foreground">
                                <LoaderCircle v-if="runningId === item.id" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                                <component :is="item.icon" v-else class="size-4" aria-hidden="true" />
                            </span>
                            <span class="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-baseline sm:gap-2">
                                <span class="truncate font-medium">{{ item.label }}</span>
                                <span v-if="item.hint" class="truncate text-xs text-muted-foreground">{{ item.hint }}</span>
                            </span>
                            <CommandShortcut class="gap-2">
                                <StatusDot v-if="item.status" :status="item.status" :label="item.statusLabel" />
                                <TimeAgo v-if="item.time" :value="item.time" class="tabular-nums" />
                                <KbdGroup v-if="item.keys" class="hidden sm:inline-flex">
                                    <Kbd v-for="k in item.keys" :key="k">{{ keyLabel(k) }}</Kbd>
                                </KbdGroup>
                                <CornerDownLeft
                                    class="hidden size-3.5 opacity-0 group-data-[highlighted]/item:opacity-100 sm:block"
                                    aria-hidden="true" />
                            </CommandShortcut>
                        </CommandItem>
                    </CommandGroup>
                </CommandList>

                <div
                    class="hidden items-center gap-4 border-t bg-muted/40 px-3 py-2 text-xs text-muted-foreground sm:flex">
                    <span class="flex items-center gap-1.5">
                        <KbdGroup><Kbd>↑</Kbd><Kbd>↓</Kbd></KbdGroup>{{ t('commandPalette.footer.navigate') }}
                    </span>
                    <span class="flex items-center gap-1.5">
                        <Kbd><CornerDownLeft class="size-3" aria-hidden="true" /></Kbd>{{ t('commandPalette.footer.open') }}
                    </span>
                    <button type="button"
                        class="ml-auto flex items-center gap-1.5 rounded-sm hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
                        @click="openShortcuts">
                        <Kbd>?</Kbd>{{ t('commandPalette.footer.shortcuts') }}
                    </button>
                </div>
            </Command>
        </DialogContent>
    </Dialog>

    <PolicySheet v-if="createSheet === 'policy'" :open="true" :policy="null"
        @update:open="(v: boolean) => { if (!v) createSheet = null }" @saved="onSheetSaved('policy')" />
    <DestinationSheet v-if="createSheet === 'destination'" :open="true" :destination="null"
        @update:open="(v: boolean) => { if (!v) createSheet = null }" @saved="onSheetSaved('destination')" />
</template>
