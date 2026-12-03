<script setup lang="ts">
// SnapshotComparePage shows what changed between two snapshots of one
// destination. It opens on a snapshot (To) and, by default, the one taken
// just before it in its series (From); either can be changed to any other
// snapshot of the destination. An agent that can reach the repository runs
// restic diff, picked as for browsing. Each changed file can be restored or
// its versions opened.

import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft, ArrowLeftRight, ArrowUpDown, GitCompareArrows, Info, RefreshCw, ServerOff } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import FileVersions from '@/components/snapshots/FileVersions.vue'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import SnapshotDiff from '@/components/snapshots/SnapshotDiff.vue'
import { useReadAgent } from '@/composables/useReadAgent'
import { formatDateTime } from '@/lib/format'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, DiffChange, PaginatedResponse, Snapshot, SnapshotDiffResponse, SnapshotRef } from '@/types'

defineOptions({ inheritAttrs: false })

const props = defineProps<{
    // id is the snapshot compared to (To), from the route.
    id: string
}>()

const route = useRoute()
const router = useRouter()
const { t } = useI18n()

const target = ref<Snapshot | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)

const reader = useReadAgent()
const { agentId, agentName, offlineAgentName, noAgentOnline } = reader

// The snapshots of the destination, newest first, by id.
const siblings = ref<Snapshot[]>([])
const byId = computed(() => new Map(siblings.value.map((s) => [s.id, s])))

// The pair compared: baseId is empty until the server picks the previous
// snapshot of the series.
const targetId = ref(props.id)
const baseId = ref(typeof route.query.base === 'string' ? route.query.base : '')

const result = ref<SnapshotDiffResponse | null>(null)
const comparing = ref(false)
const diffError = ref<string | null>(null)
// first is set when To is the first snapshot of its series and no From was
// picked: there is nothing to compare it with by default.
const first = ref(false)

// groups lists the snapshots to pick from by policy (by host for imported
// snapshots), newest first, To's own series first. The compared pair is
// always there, even when it is older than the listed snapshots.
const groups = computed(() => {
    const list: (SnapshotRef & Partial<Snapshot>)[] = [...siblings.value]
    for (const r of [result.value?.base, result.value?.target]) {
        if (r && !list.some((s) => s.id === r.id)) list.push(r)
    }
    const own = target.value ? seriesName(target.value) : ''
    const byName = new Map<string, { name: string; items: { id: string; label: string }[] }>()
    for (const s of [...list].sort((a, b) => b.created_at.localeCompare(a.created_at))) {
        const name = s.destination_id ? seriesName(s) : own
        if (!byName.has(name)) byName.set(name, { name, items: [] })
        byName.get(name)!.items.push({ id: s.id, label: optionLabel(s) })
    }
    return [...byName.values()].sort((a, b) => Number(b.name === own) - Number(a.name === own))
})

function seriesName(s: Partial<Snapshot>): string {
    return s.policy_name || t('snapshotCompare.importedFrom', { host: s.hostname ?? '' })
}

function optionLabel(s: SnapshotRef): string {
    return t('snapshotCompare.option', { date: formatDateTime(s.created_at), id: s.restic_snapshot_id.slice(0, 8) })
}

const same = computed(() => baseId.value !== '' && baseId.value === targetId.value)

// reversed: From was taken after To, so the changes read backwards.
const reversed = computed(() => {
    const r = result.value
    return !!r && r.base.created_at > r.target.created_at
})

async function fetchTarget() {
    loading.value = true
    error.value = null
    try {
        const res = await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${props.id}`)
        target.value = res.data
        if (res.data.destination_deleted) return
        await Promise.all([reader.pick(res.data), fetchSiblings(res.data.destination_id)])
        await compare()
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('snapshotCompare.loadFailed'))
    } finally {
        loading.value = false
    }
}

async function fetchSiblings(destinationId: string) {
    try {
        const params = new URLSearchParams({ destination_id: destinationId, limit: '100' })
        const res = await api<ApiResponse<PaginatedResponse<Snapshot>>>(`/api/v1/snapshots?${params}`)
        siblings.value = res.data.items ?? []
    } catch {
        // The pickers then only offer the compared pair.
        siblings.value = []
    }
}

// Answers to an earlier pick are dropped: only the last one is shown.
let run = 0

async function compare() {
    if (!agentId.value || same.value) return
    const mine = ++run
    comparing.value = true
    diffError.value = null
    first.value = false
    try {
        const params = new URLSearchParams({ agent_id: agentId.value })
        if (baseId.value) params.set('base', baseId.value)
        const res = await api<ApiResponse<SnapshotDiffResponse>>(`/api/v1/snapshots/${targetId.value}/diff?${params}`)
        if (mine !== run) return
        result.value = res.data
        baseId.value = res.data.base.id
        syncRoute()
    } catch (e: any) {
        if (mine !== run) return
        result.value = null
        const status = e?.status ?? e?.response?.status
        if (status === 422 && !baseId.value) first.value = true
        else diffError.value = apiErrorMessage(e, t('snapshotCompare.failed'))
    } finally {
        if (mine === run) comparing.value = false
    }
}

// syncRoute records the pair in the address, so the page can be shared and
// reloaded as it is. synced is that address, which the route watcher skips.
let synced = ''
function syncRoute() {
    const to = router.resolve({ path: `/snapshots/${targetId.value}/compare`, query: { ...route.query, base: baseId.value || undefined } })
    if (to.fullPath === route.fullPath) return
    synced = to.fullPath
    router.replace(to)
}

function pickBase(id: unknown) {
    if (typeof id !== 'string' || id === baseId.value) return
    baseId.value = id
    compare()
}

function pickTarget(id: unknown) {
    if (typeof id !== 'string' || id === targetId.value) return
    targetId.value = id
    compare()
}

function swap() {
    if (!baseId.value) return
    ;[baseId.value, targetId.value] = [targetId.value, baseId.value]
    compare()
}

function onAgentSelected(item: Record<string, unknown> | null) {
    reader.chosen(item)
    compare()
}

function back() {
    if (window.history.state?.back) router.back()
    else router.push('/snapshots')
}

// ── Row actions ───────────────────────────────────────────────────────────
// A removed file is only in From: its versions and restore start there.

const actionError = ref<string | null>(null)
const versionsOpen = ref(false)
const versionsPath = ref('')
const versionsOf = ref<Snapshot | null>(null)
const restoreOpen = ref(false)
const restorePaths = ref<string[]>([])
const restoreFrom = ref<Snapshot | null>(null)

async function snapshotOf(id: string): Promise<Snapshot | null> {
    if (target.value?.id === id) return target.value
    const known = byId.value.get(id)
    if (known) return known
    actionError.value = null
    try {
        return (await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${id}`)).data
    } catch (e: any) {
        actionError.value = apiErrorMessage(e, t('snapshotCompare.loadFailed'))
        return null
    }
}

function sideOf(c: DiffChange): string {
    const r = result.value!
    return c.kind === 'removed' ? r.base.id : r.target.id
}

async function openVersions(c: DiffChange) {
    const s = await snapshotOf(sideOf(c))
    if (!s) return
    versionsOf.value = s
    versionsPath.value = c.path
    versionsOpen.value = true
}

async function openRestore(c: DiffChange) {
    const s = await snapshotOf(sideOf(c))
    if (!s) return
    restoreFrom.value = s
    restorePaths.value = [c.path]
    restoreOpen.value = true
}

async function restoreVersion(id: string) {
    const s = await snapshotOf(id)
    if (!s) return
    restoreFrom.value = s
    restorePaths.value = [versionsPath.value]
    versionsOpen.value = false
    restoreOpen.value = true
}

onMounted(fetchTarget)

// The browser history can lead back to another pair: compare that one.
watch(() => route.fullPath, (path) => {
    if (path === synced) return
    const base = typeof route.query.base === 'string' ? route.query.base : ''
    if (props.id === targetId.value && base === baseId.value) return
    targetId.value = props.id
    baseId.value = base
    compare()
})
</script>

<template>
    <div class="flex flex-col gap-6 p-4 sm:p-6">

        <!-- ── Header ─────────────────────────────────────────────────────── -->
        <div class="flex min-w-0 items-center gap-3">
            <Button variant="ghost" size="icon" :aria-label="t('snapshotCompare.back')" @click="back">
                <ArrowLeft class="size-4" />
            </Button>
            <div class="min-w-0">
                <h1 class="text-2xl font-semibold tracking-tight">{{ t('snapshotCompare.title') }}</h1>
                <div v-if="loading" class="mt-1.5"><Skeleton class="h-4 w-48" /></div>
                <p v-else-if="target" class="mt-0.5 truncate text-sm text-muted-foreground">
                    <span v-if="target.policy_name">{{ target.policy_name }} · </span>{{ target.destination_name }}
                </p>
            </div>
        </div>

        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <div v-if="!loading && target?.destination_deleted"
            class="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-12 text-center">
            <p class="font-medium">{{ t('snapshotCompare.destDeletedTitle') }}</p>
            <p class="max-w-lg text-sm text-muted-foreground">
                {{ t('snapshotCompare.destDeletedBody', { name: target.destination_name }) }}
            </p>
        </div>

        <template v-else-if="!loading && target">
            <!-- ── The pair and the agent ───────────────────────────────── -->
            <section class="flex flex-col gap-4 rounded-lg border bg-card p-4 shadow-xs" :aria-label="t('snapshotCompare.pickLabel')">
                <div class="grid grid-cols-1 items-end gap-1 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] sm:gap-3">
                    <div class="flex min-w-0 flex-col gap-1.5">
                        <label id="compare-from" class="text-sm font-medium">{{ t('snapshotCompare.from') }}</label>
                        <Select :model-value="baseId" @update:model-value="pickBase">
                            <SelectTrigger class="w-full tabular-nums" aria-labelledby="compare-from" data-testid="compare-from">
                                <SelectValue :placeholder="t('snapshotCompare.pick')" />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectGroup v-for="g in groups" :key="g.name">
                                    <SelectLabel v-if="groups.length > 1">{{ g.name }}</SelectLabel>
                                    <SelectItem v-for="o in g.items" :key="o.id" :value="o.id" class="tabular-nums">{{ o.label }}</SelectItem>
                                </SelectGroup>
                            </SelectContent>
                        </Select>
                    </div>
                    <Button variant="ghost" size="icon" class="-mb-2 justify-self-center sm:mb-0" :disabled="!baseId || comparing"
                        :aria-label="t('snapshotCompare.swap')" :title="t('snapshotCompare.swap')" @click="swap">
                        <ArrowUpDown class="size-4 sm:hidden" aria-hidden="true" />
                        <ArrowLeftRight class="hidden size-4 sm:block" aria-hidden="true" />
                    </Button>
                    <div class="flex min-w-0 flex-col gap-1.5">
                        <label id="compare-to" class="text-sm font-medium">{{ t('snapshotCompare.to') }}</label>
                        <Select :model-value="targetId" @update:model-value="pickTarget">
                            <SelectTrigger class="w-full tabular-nums" aria-labelledby="compare-to" data-testid="compare-to">
                                <SelectValue :placeholder="t('snapshotCompare.pick')" />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectGroup v-for="g in groups" :key="g.name">
                                    <SelectLabel v-if="groups.length > 1">{{ g.name }}</SelectLabel>
                                    <SelectItem v-for="o in g.items" :key="o.id" :value="o.id" class="tabular-nums">{{ o.label }}</SelectItem>
                                </SelectGroup>
                            </SelectContent>
                        </Select>
                    </div>
                </div>

                <div class="flex flex-col gap-1.5 border-t pt-4" role="group" aria-labelledby="compare-agent-label">
                    <p id="compare-agent-label" class="text-sm font-medium">{{ t('snapshotBrowse.readWithAgent') }}</p>
                    <div class="flex items-center gap-2">
                        <AsyncCombobox
                            class="w-full sm:w-72"
                            endpoint="/api/v1/agents?status=online"
                            :model-value="agentId"
                            :initial-label="agentName"
                            :placeholder="t('snapshotBrowse.selectAgent')"
                            @update:model-value="agentId = $event"
                            @update:item="onAgentSelected"
                        />
                        <Button variant="outline" size="icon" :disabled="!agentId || comparing || same"
                            :aria-label="t('snapshotBrowse.reload')" :title="t('snapshotBrowse.reload')" @click="compare">
                            <RefreshCw class="size-4" aria-hidden="true" />
                        </Button>
                    </div>
                    <p v-if="offlineAgentName && agentId" class="flex items-start gap-1.5 text-xs text-muted-foreground">
                        <Info class="mt-px size-3.5 shrink-0" aria-hidden="true" />
                        {{ t('snapshotBrowse.agentOfflineNote', { offline: offlineAgentName, agent: agentName }) }}
                    </p>
                </div>
            </section>

            <Alert v-if="actionError" variant="destructive">
                <AlertDescription>{{ actionError }}</AlertDescription>
            </Alert>

            <!-- ── Result ───────────────────────────────────────────────── -->
            <div v-if="!agentId" class="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-12 text-center">
                <ServerOff class="size-8 text-muted-foreground" aria-hidden="true" />
                <p class="font-medium">
                    {{ noAgentOnline ? t('snapshotBrowse.noAgentTitle') : t('snapshotBrowse.selectAgentTitle') }}
                </p>
                <p class="max-w-md text-sm text-muted-foreground">
                    {{ t('snapshotBrowse.selectAgentHint', { destination: target.destination_name }) }}
                </p>
            </div>

            <p v-else-if="same" class="rounded-lg border border-dashed px-6 py-10 text-center text-sm text-muted-foreground" role="status">
                {{ t('snapshotCompare.same') }}
            </p>

            <div v-else-if="comparing" class="flex flex-col gap-4" aria-busy="true">
                <p class="text-sm text-muted-foreground" role="status">{{ t('snapshotCompare.comparing') }}</p>
                <div class="grid grid-cols-3 gap-2 sm:gap-3">
                    <Skeleton v-for="n in 3" :key="n" class="h-20 rounded-lg" />
                </div>
                <div class="flex flex-col gap-3 rounded-lg border p-4">
                    <Skeleton v-for="n in 6" :key="n" class="h-5" :style="{ width: `${88 - n * 8}%` }" />
                </div>
            </div>

            <div v-else-if="first" class="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-12 text-center">
                <GitCompareArrows class="size-8 text-muted-foreground" aria-hidden="true" />
                <p class="font-medium">{{ t('snapshotCompare.firstTitle') }}</p>
                <p class="max-w-md text-sm text-muted-foreground">
                    {{ t('snapshotCompare.firstBody', { destination: target.destination_name }) }}
                </p>
            </div>

            <div v-else-if="diffError" class="flex flex-col items-center gap-3 rounded-lg border px-6 py-10 text-center">
                <p class="max-w-lg text-sm text-status-failing">{{ diffError }}</p>
                <Button variant="outline" size="sm" @click="compare">
                    <RefreshCw class="mr-1.5 size-4" aria-hidden="true" />
                    {{ t('snapshotCompare.retry') }}
                </Button>
            </div>

            <template v-else-if="result">
                <p v-if="reversed" class="flex items-start gap-1.5 text-sm text-muted-foreground">
                    <Info class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                    {{ t('snapshotCompare.reverse') }}
                </p>
                <SnapshotDiff :diff="result.diff" actions @versions="openVersions" @restore="openRestore" />
            </template>
        </template>

        <FileVersions
            :open="versionsOpen"
            :snapshot="versionsOf"
            :path="versionsPath"
            :agent-id="agentId"
            @update:open="versionsOpen = $event"
            @restore="restoreVersion"
        />

        <RestoreSheet
            :open="restoreOpen"
            :snapshot="restoreFrom"
            :preset-paths="restorePaths"
            :preset-agent="agentId ? { id: agentId, name: agentName } : null"
            @update:open="restoreOpen = $event"
        />
    </div>
</template>
