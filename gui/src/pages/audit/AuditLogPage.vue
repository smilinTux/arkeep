<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ChevronLeft, ChevronRight, ScrollText } from '@lucide/vue'
import RefreshButton from '@/components/shared/RefreshButton.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { requestOrder } from '@/lib/requestOrder'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, AuditLog } from '@/types'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import PageHeader from '@/components/shared/PageHeader.vue'
import ResponsiveList from '@/components/shared/ResponsiveList.vue'
import { EMPTY_VALUE } from '@/lib/format'
import type { ListColumn } from '@/components/shared/listColumns'

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

const entries = ref<AuditLog[]>([])
const { t } = useI18n()

// On a phone: who did it and what on top, then when and on what; the
// address stays in the table.
const columns = computed<ListColumn[]>(() => [
    { key: 'time', label: t('audit.colTimestamp'), headClass: 'w-40', class: 'text-sm text-muted-foreground whitespace-nowrap' },
    { key: 'user', label: t('audit.colUser'), mobile: 'title', class: 'text-sm' },
    { key: 'action', label: t('audit.colAction'), mobile: 'status', headClass: 'w-48' },
    { key: 'resource', label: t('audit.colResource'), class: 'text-sm text-muted-foreground' },
    { key: 'ip', label: t('audit.colIp'), from: 'lg', mobile: 'hidden', headClass: 'w-32', class: 'text-xs text-muted-foreground font-mono' },
    { key: 'expand', mobile: 'status', headClass: 'w-10', class: 'text-right' },
])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)
const expandedRow = ref<string | null>(null)

// Filters
const actionFilter = ref('all')
const emailFilter = ref('')
let emailDebounceTimer: ReturnType<typeof setTimeout> | null = null

// Pagination
const page = ref(1)
const pageSize = 50

const offset = computed(() => (page.value - 1) * pageSize)
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

// ---------------------------------------------------------------------------
// Action groups for the filter select
// ---------------------------------------------------------------------------

const ACTION_OPTIONS = computed(() => [
    { value: 'all',           label: t('audit.allActions') },
    { value: 'auth.',         label: t('audit.auth') },
    { value: 'policy.',       label: t('audit.policies') },
    { value: 'snapshot.',     label: t('audit.snapshots') },
    { value: 'agent.',        label: t('audit.agents') },
    { value: 'destination.',  label: t('audit.destinations') },
    { value: 'user.',         label: t('audit.users') },
    { value: 'settings.',     label: t('audit.settings') },
])

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// actionBadgeClass returns Tailwind colour classes for the action category.
function actionBadgeClass(action: string): string {
    if (action.startsWith('auth.'))        return 'bg-green-500/10 text-green-700 dark:text-green-400 border-green-500/20'
    if (action.startsWith('policy.'))      return 'bg-blue-500/10 text-blue-700 dark:text-blue-400 border-blue-500/20'
    if (action.startsWith('snapshot.'))    return 'bg-violet-500/10 text-violet-700 dark:text-violet-400 border-violet-500/20'
    if (action.startsWith('agent.'))       return 'bg-cyan-500/10 text-cyan-700 dark:text-cyan-400 border-cyan-500/20'
    if (action.startsWith('destination.')) return 'bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/20'
    if (action.startsWith('user.'))        return 'bg-rose-500/10 text-rose-700 dark:text-rose-400 border-rose-500/20'
    if (action.startsWith('settings.'))    return 'bg-orange-500/10 text-orange-700 dark:text-orange-400 border-orange-500/20'
    return 'bg-muted text-muted-foreground border-border'
}



// Abbreviate a UUID for display: show first 8 chars followed by ellipsis.
function shortID(id: string): string {
    if (!id) return '—'
    return id.length > 8 ? id.slice(0, 8) + '…' : id
}

function prettyDetails(details: Record<string, unknown>): string {
    try {
        return JSON.stringify(details, null, 2)
    } catch {
        return ''
    }
}

function toggleExpand(id: string) {
    expandedRow.value = expandedRow.value === id ? null : id
}

function hasDetails(entry: AuditLog): boolean {
    return Object.keys(entry.details).length > 0
}

// ---------------------------------------------------------------------------
// Data fetching
// ---------------------------------------------------------------------------

// Answers older than the one shown are dropped (see requestOrder): a live
// refresh may answer after a page, sort or filter change.
const beginRequest = requestOrder()

async function fetchEntries({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet) {
        loading.value = true
        error.value = null
    }
    try {
        const params = new URLSearchParams({
            limit: String(pageSize),
            offset: String(offset.value),
        })
        if (actionFilter.value !== 'all') params.set('action', actionFilter.value)
        if (emailFilter.value.trim()) {
            // The API doesn't have an email filter, so we use user_id workaround.
            // For now we filter client-side after fetch — or pass action only.
            // Note: the server filters by user_id UUID, not email. Email filter
            // is applied client-side on the loaded page.
        }

        const res = await api<ApiResponse<{ items: AuditLog[]; total: number }>>(
            `/api/v1/audit?${params.toString()}`
        )
        if (!request.show()) return
        entries.value = res.data.items
        total.value = res.data.total
        error.value = null
    } catch (e: any) {
        if (request.stale) return
        error.value = apiErrorMessage(e, t('audit.loadFailed'))
    } finally {
        if (!quiet) loading.value = false
    }
}

// Client-side email filter applied on top of server-side action filter.
const filteredEntries = computed(() => {
    const q = emailFilter.value.trim().toLowerCase()
    if (!q) return entries.value
    return entries.value.filter(e => e.user_email.toLowerCase().includes(q))
})

// Reset to page 1 when filters change.
watch(actionFilter, () => { page.value = 1; fetchEntries() })
watch(emailFilter, () => {
    if (emailDebounceTimer) clearTimeout(emailDebounceTimer)
    emailDebounceTimer = setTimeout(() => { page.value = 1; fetchEntries() }, 400)
})
watch(page, () => fetchEntries())

onMounted(fetchEntries)

// Refresh in place when an entry is added to the audit log on the server.
useLiveRefresh('audit', fetchEntries)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- Page header -->
        <PageHeader :title="t('audit.title')" :description="t('audit.subtitle')">
            <template #extra>
                <RefreshButton live :loading="loading" :refresh="fetchEntries" />
            </template>
        </PageHeader>

        <!-- Error banner -->
        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- Filter bar -->
        <div class="flex items-center gap-3 flex-wrap">
            <Select v-model="actionFilter">
                <SelectTrigger class="w-52">
                    <SelectValue :placeholder="t('audit.allActions')" />
                </SelectTrigger>
                <SelectContent>
                    <SelectItem v-for="opt in ACTION_OPTIONS" :key="opt.value" :value="opt.value">
                        {{ opt.label }}
                    </SelectItem>
                </SelectContent>
            </Select>

            <Input
                v-model="emailFilter"
                :placeholder="t('audit.filterEmail')"
                class="w-60"
            />

            <span v-if="!loading" class="text-sm text-muted-foreground ml-auto">
                {{ t('audit.count', total, { named: { n: total } }) }}
            </span>
        </div>

        <ResponsiveList :items="filteredEntries" :columns="columns" :loading="loading" :skeleton-rows="8"
            :label="t('audit.title')" :select="(entry) => toggleExpand(entry.id)" :selectable="hasDetails"
            :expanded="(entry) => expandedRow === entry.id">
            <template #time="{ item: entry }">
                <TimeAgo :value="entry.created_at" />
            </template>
            <template #user="{ item: entry }">{{ entry.user_email }}</template>
            <template #action="{ item: entry }">
                <Badge variant="outline" :class="actionBadgeClass(entry.action)">
                    {{ entry.action }}
                </Badge>
            </template>
            <template #resource="{ item: entry }">
                <span v-if="entry.resource_type" class="font-medium text-foreground">{{ entry.resource_type }}</span>
                <span v-if="entry.resource_id" class="ml-1 font-mono text-xs">{{ shortID(entry.resource_id) }}</span>
                <span v-if="!entry.resource_type && !entry.resource_id">{{ EMPTY_VALUE }}</span>
            </template>
            <template #ip="{ item: entry }">{{ entry.ip_address || EMPTY_VALUE }}</template>
            <template #expand="{ item: entry }">
                <span v-if="hasDetails(entry)" class="text-xs text-muted-foreground select-none" aria-hidden="true">
                    {{ expandedRow === entry.id ? '▲' : '▼' }}
                </span>
            </template>
            <template #detail="{ item: entry }">
                <pre class="p-4 text-xs font-mono text-muted-foreground whitespace-pre-wrap break-all">{{ prettyDetails(entry.details) }}</pre>
            </template>
            <template #empty>
                <div class="flex flex-col items-center justify-center gap-3 py-16 text-center">
                    <div class="p-4 rounded-full bg-muted">
                        <ScrollText class="w-10 h-10 text-muted-foreground" />
                    </div>
                    <div>
                        <p class="font-medium">{{ t('audit.empty') }}</p>
                        <p class="mt-1 text-sm text-muted-foreground">
                            {{ t('audit.emptyDetail') }}
                        </p>
                    </div>
                </div>
            </template>
        </ResponsiveList>

        <!-- Pagination -->
        <div v-if="totalPages > 1" class="flex items-center justify-between">
            <span class="text-sm text-muted-foreground">
                {{ t('audit.pageOf', { page, total: totalPages }) }}
            </span>
            <div class="flex items-center gap-2">
                <Button variant="outline" size="icon" :disabled="page <= 1 || loading" @click="page--">
                    <ChevronLeft class="w-4 h-4" />
                </Button>
                <Button variant="outline" size="icon" :disabled="page >= totalPages || loading" @click="page++">
                    <ChevronRight class="w-4 h-4" />
                </Button>
            </div>
        </div>

    </div>
</template>
