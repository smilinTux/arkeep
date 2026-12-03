<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
    MoreHorizontal,
    PencilLine,
    Trash2,
    Server,
    Eye,
    Plus,
} from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import EmptyState from '@/components/shared/EmptyState.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { agentBadge } from '@/lib/status'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import { useI18n } from 'vue-i18n'
import { wsClient } from '@/services/websocket'
import type { Agent, AgentStatus, ApiResponse } from '@/types'
import AgentSheet from '@/components/agents/AgentSheet.vue'
import { useAddAgent } from '@/composables/useAddAgent'
import AgentDeleteDialog from '@/components/agents/AgentDeleteDialog.vue'
import UpgradeIndicator from '@/components/shared/UpgradeIndicator.vue'
import { useListSort } from '@/composables/useListSort'
import { useUpdateStore } from '@/stores/update'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { EMPTY_VALUE } from '@/lib/format'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import type { ListColumn } from '@/components/shared/listColumns'
import type { PageAction } from '@/components/shared/pageActions'

// The list endpoint returns { items, total } — not aligned with PaginatedResponse
// in types/index.ts which reflects a different shape. We type it inline here.
interface AgentListResponse {
    items: Agent[]
    total: number
}

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const router = useRouter()
const updateStore = useUpdateStore()
const authStore = useAuthStore()
const { openAddAgent } = useAddAgent()

// Adding an agent is the page's main action, for admins.
const headerActions = computed<PageAction[]>(() => [
    { key: 'add-agent', label: t('agents.addAgent'), icon: Plus, kind: 'primary', hidden: !authStore.isAdmin, onSelect: openAddAgent },
])
const { t } = useI18n()

const agents = ref<Agent[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)

const page = ref(1)
const pageSize = 20

// Server-side column sort, kept in the URL; by name when unset (issue #320).
const listSort = useListSort('agents', { keys: ['name', 'hostname', 'os', 'version', 'status', 'last_seen'], key: 'name' })
const sortParams = listSort.queryParams

// On a phone: name and connection on top, then host name, version and last
// contact. Platform and version give way first on narrow tables.
const columns = computed<ListColumn[]>(() => [
    { key: 'name', label: t('agents.colName'), sort: 'name', mobile: 'title', class: 'font-medium' },
    { key: 'hostname', label: t('agents.colHostname'), sort: 'hostname', from: 'lg', class: 'font-mono text-sm text-muted-foreground' },
    { key: 'os', label: t('agents.colOsArch'), sort: 'os', from: 'xl', mobile: 'hidden', class: 'text-sm text-muted-foreground' },
    { key: 'version', label: t('agents.colVersion'), sort: 'version', from: 'lg', class: 'font-mono text-sm text-muted-foreground' },
    { key: 'status', label: t('agents.colStatus'), sort: 'status', mobile: 'status' },
    { key: 'lastSeen', label: t('agents.colLastSeen'), sort: 'last_seen', sortFirst: 'desc', mobileLabel: true, class: 'text-sm text-muted-foreground' },
])

// Tracks live status overrides received via WebSocket.
// Keyed by agent ID so we only override the field that changed without
// re-fetching the full list.
const liveStatus = ref<Record<string, AgentStatus>>({})

// Delete confirmation dialog
const deleteDialogOpen = ref(false)
const agentToDelete = ref<Agent | null>(null)

// Edit sheet
const editSheetOpen = ref(false)
const agentToEdit = ref<Agent | null>(null)

// WebSocket unsubscribe handles — one per visible agent.
const unsubscribers = ref<Array<() => void>>([])

// ---------------------------------------------------------------------------
// Computed
// ---------------------------------------------------------------------------

const offset = computed(() => (page.value - 1) * pageSize)
const totalPages = computed(() => Math.ceil(total.value / pageSize))

// Merge fetched agents with live status overrides.
const mergedAgents = computed(() =>
    agents.value.map((a) => ({
        ...a,
        status: liveStatus.value[a.id] ?? a.status,
    }))
)

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): a live
// refresh may answer after a page, sort or filter change.
const beginRequest = requestOrder()

async function fetchAgents({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const res = await api<ApiResponse<AgentListResponse>>(
            `/api/v1/agents?limit=${pageSize}&offset=${offset.value}${sortParams.value}`
        )
        if (!request.show()) return
        agents.value = res.data.items
        total.value = res.data.total
        subscribeToAgents()
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('agents.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

// ---------------------------------------------------------------------------
// WebSocket subscriptions
// ---------------------------------------------------------------------------

// Subscribe to agent:<id> for every agent currently in the list.
// Previous subscriptions are torn down first to avoid duplicates on page change.
function subscribeToAgents() {
    teardownSubscriptions()

    for (const agent of agents.value) {
        const topic = `agent:${agent.id}`
        const unsub = wsClient.subscribe(topic, (msg: any) => {
            if (msg?.type === 'agent.status' && msg?.payload?.status) {
                liveStatus.value = {
                    ...liveStatus.value,
                    [agent.id]: msg.payload.status as AgentStatus,
                }
            }
        })
        unsubscribers.value.push(unsub)
    }
}

function teardownSubscriptions() {
    for (const unsub of unsubscribers.value) unsub()
    unsubscribers.value = []
}

// ---------------------------------------------------------------------------
// Pagination
// ---------------------------------------------------------------------------

// A new sort starts again from the first page.
watch(sortParams, () => {
    page.value = 1
    fetchAgents()
})

async function goToPage(p: number) {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    await fetchAgents()
}

// ---------------------------------------------------------------------------
// Delete
// ---------------------------------------------------------------------------

function openDeleteDialog(agent: Agent) {
    agentToDelete.value = agent
    deleteDialogOpen.value = true
}

async function onDeleted() {
    agentToDelete.value = null
    // If we deleted the last item on a page, go back one page.
    if (agents.value.length === 1 && page.value > 1) {
        page.value--
    }
    await fetchAgents()
}

// ---------------------------------------------------------------------------
// Navigation
// ---------------------------------------------------------------------------

function goToDetail(agent: Agent) {
    router.push(`/agents/${agent.id}`)
}

function openEditSheet(agent: Agent) {
    agentToEdit.value = agent
    editSheetOpen.value = true
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------



// Returns true when the agent's version is older than the latest known release.
function isAgentOutdated(agentVersion: string): boolean {
    const latest = updateStore.latestVersion
    if (!latest || !agentVersion) return false
    return compareVersions(agentVersion, latest) < 0
}

// Compares two semver strings (with or without leading 'v').
// Returns -1 if a < b, 0 if equal, 1 if a > b.
function compareVersions(a: string, b: string): number {
    const parse = (v: string) =>
        v.replace(/^v/, '').split('.').map((p) => parseInt(p.split('-')[0] ?? '0', 10))
    const pa = parse(a)
    const pb = parse(b)
    for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
        const diff = (pa[i] ?? 0) - (pb[i] ?? 0)
        if (diff !== 0) return diff < 0 ? -1 : 1
    }
    return 0
}

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

onMounted(fetchAgents)

onUnmounted(teardownSubscriptions)

// Refresh in place when an agent is added, renamed or deleted, or changes
// status, on the server.
useLiveRefresh('agents', fetchAgents)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Header -->
        <PageHeader :title="t('agents.title')" :description="t('agents.subtitle')" :actions="headerActions">
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="fetchAgents" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <ResponsiveList :items="mergedAgents" :columns="columns" :loading="loading" :sort="listSort"
            :label="t('agents.title')" :to="(agent) => `/agents/${agent.id}`"
            :row-label="(agent) => t('agents.viewAgent', { name: agent.name })">
            <template #name="{ item: agent }">{{ agent.name }}</template>
            <template #hostname="{ item: agent }">{{ agent.hostname || EMPTY_VALUE }}</template>
            <template #os="{ item: agent }">
                <span v-if="agent.os || agent.arch">
                    {{ [agent.os, agent.arch].filter(Boolean).join(' / ') }}
                </span>
                <span v-else>{{ EMPTY_VALUE }}</span>
            </template>
            <template #version="{ item: agent }">
                <div class="flex items-center gap-1.5">
                    <span>{{ agent.version || EMPTY_VALUE }}</span>
                    <UpgradeIndicator
                        v-if="agent.version"
                        :show="isAgentOutdated(agent.version)"
                        :version="updateStore.latestVersion"
                        tooltip-side="top"
                    />
                </div>
            </template>
            <template #status="{ item: agent }">
                <StatusBadge v-bind="agentBadge(agent.status)" />
            </template>
            <template #lastSeen="{ item: agent }">
                <TimeAgo :value="agent.last_seen_at" />
            </template>
            <template #actions="{ item: agent }">
                <DropdownMenu>
                    <DropdownMenuTrigger as-child>
                        <Button variant="ghost" size="icon" class="w-8 h-8">
                            <MoreHorizontal class="w-4 h-4" />
                            <span class="sr-only">{{ t('agents.openActions') }}</span>
                        </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem @click="goToDetail(agent)">
                            <Eye class="w-4 h-4 mr-2" />
                            {{ t('agents.view') }}
                        </DropdownMenuItem>
                        <DropdownMenuItem v-if="authStore.isAdmin" @click="openEditSheet(agent)">
                            <PencilLine class="w-4 h-4 mr-2" />
                            {{ t('common.edit') }}
                        </DropdownMenuItem>
                        <DropdownMenuSeparator v-if="authStore.isAdmin" />
                        <DropdownMenuItem v-if="authStore.isAdmin"
                            class="text-destructive focus:text-destructive"
                            @click="openDeleteDialog(agent)">
                            <Trash2 class="w-4 h-4 mr-2" />
                            {{ t('common.delete') }}
                        </DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </template>
            <template #empty>
                <EmptyState :icon="Server" :title="t('agents.empty')" :description="t('agents.emptyDetail')">
                    <Button v-if="authStore.isAdmin" size="sm" @click="openAddAgent">
                        <Plus class="w-4 h-4" />
                        {{ t('agents.addAgent') }}
                    </Button>
                </EmptyState>
            </template>
        </ResponsiveList>

        <!-- Pagination -->
        <div v-if="!loading && totalPages > 1" class="flex items-center justify-between text-sm text-muted-foreground">
            <span>
                {{ t('agents.showing', {
                    from: offset + 1,
                    to: Math.min(offset + pageSize, total),
                    total,
                }) }}
            </span>
            <div class="flex items-center gap-2">
                <Button variant="outline" size="sm" :disabled="page === 1" @click="goToPage(page - 1)">
                    {{ t('agents.previous') }}
                </Button>
                <span class="px-2">{{ page }} / {{ totalPages }}</span>
                <Button variant="outline" size="sm" :disabled="page === totalPages" @click="goToPage(page + 1)">
                    {{ t('agents.next') }}
                </Button>
            </div>
        </div>

    </div>

    <!-- Edit agent sheet -->
    <AgentSheet v-if="agentToEdit" :agent="agentToEdit" :open="editSheetOpen" @update:open="editSheetOpen = $event"
        @saved="fetchAgents" />

    <!-- Delete confirmation dialog -->
    <AgentDeleteDialog :open="deleteDialogOpen" :agent="agentToDelete" @update:open="deleteDialogOpen = $event"
        @deleted="onDeleted" />
</template>