<script setup lang="ts">
// SnapshotBrowsePage — file browser for one snapshot.
//
// The browser opens at what was backed up (the folder that holds the
// snapshot's paths) rather than at the filesystem root; breadcrumbs lead up
// from there. Files are read one directory at a time through an agent that
// can reach the repository: the snapshot's own agent when it is online,
// otherwise the first online agent (any other can be chosen). Admins can
// download a file, or a folder as a ZIP archive, and restore a selection.

import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
    ArchiveRestore,
    ArrowLeft,
    ArrowUp,
    Download,
    History,
    Info,
    RefreshCw,
    Search,
    ServerOff,
    X,
} from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import { Badge } from '@/components/ui/badge'
import {
    Breadcrumb,
    BreadcrumbEllipsis,
    BreadcrumbItem,
    BreadcrumbLink,
    BreadcrumbList,
    BreadcrumbPage,
    BreadcrumbSeparator,
} from '@/components/ui/breadcrumb'
import { Button } from '@/components/ui/button'
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import FileVersions from '@/components/snapshots/FileVersions.vue'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import SnapshotFileTree from '@/components/snapshots/SnapshotFileTree.vue'
import { formatBytes } from '@/lib/format'
import { commonDir, parentDir, pathCrumbs } from '@/lib/snapshotTree'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { Agent, ApiResponse, PaginatedResponse, Snapshot, SnapshotBrowseResponse, SnapshotFileEntry } from '@/types'

defineOptions({ inheritAttrs: false })

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t } = useI18n()
const snapshotId = computed(() => route.params.id as string)

const snapshot = ref<Snapshot | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)

// The agent that reads the repository, and why it is not the snapshot's own
// agent when that one is offline.
const agentId = ref('')
const agentName = ref('')
const offlineAgentName = ref('')
const noAgentOnline = ref(false)

// The folder at the top of the tree, and its children.
const currentPath = ref('/')
const entries = ref<SnapshotFileEntry[]>([])
const browsing = ref(false)
const browseError = ref<string | null>(null)
const filter = ref('')
const selectedPaths = ref<string[]>([])

// Every entry listed so far, by path: the selection bar sums the sizes of the
// selected files from it.
const known = new Map<string, SnapshotFileEntry>()

const actionError = ref<string | null>(null)
const restoreOpen = ref(false)
// What the restore sheet restores: the selection, or the whole snapshot.
const restorePaths = ref<string[]>([])
// The snapshot the sheet restores from, when it is not this one: a version
// of a file picked in its history.
const restoreFrom = ref<Snapshot | null>(null)

function openRestore(paths: string[]) {
    restoreFrom.value = null
    restorePaths.value = [...paths]
    restoreOpen.value = true
}

// The file whose versions are shown.
const versionsOpen = ref(false)
const versionsPath = ref('')

function openVersions(entry: SnapshotFileEntry) {
    versionsPath.value = entry.path
    versionsOpen.value = true
}

// restoreVersion restores the file of the versions panel from snapshotId.
async function restoreVersion(id: string) {
    actionError.value = null
    try {
        restoreFrom.value = id === snapshot.value?.id
            ? null
            : (await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${id}`)).data
    } catch (e: any) {
        actionError.value = apiErrorMessage(e, t('snapshotBrowse.loadFailed'))
        return
    }
    restorePaths.value = [versionsPath.value]
    versionsOpen.value = false
    restoreOpen.value = true
}

async function fetchSnapshot() {
    loading.value = true
    error.value = null
    try {
        const res = await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${snapshotId.value}`)
        snapshot.value = res.data
        // A deleted destination's credentials were erased: there is nothing
        // to browse with, only a full restore with re-entered credentials.
        if (res.data.destination_deleted) return
        await pickAgent(res.data)
        if (!agentId.value) return
        const asked = typeof route.query.path === 'string' ? route.query.path : ''
        await openStart(asked || commonDir(res.data.paths ?? []))
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('snapshotBrowse.loadFailed'))
    } finally {
        loading.value = false
    }
}

// pickAgent reads with the snapshot's own agent when it is online, otherwise
// with the first online agent (an imported snapshot has no agent of its own).
async function pickAgent(s: Snapshot) {
    if (s.agent_id) {
        try {
            const res = await api<ApiResponse<Agent>>(`/api/v1/agents/${s.agent_id}`)
            if (res.data.status === 'online') {
                agentId.value = res.data.id
                agentName.value = res.data.name
                return
            }
            offlineAgentName.value = res.data.name
        } catch {
            offlineAgentName.value = s.agent_name
        }
    }
    try {
        const res = await api<ApiResponse<PaginatedResponse<Agent>>>('/api/v1/agents?status=online&limit=1')
        const first = res.data.items?.[0]
        if (first) {
            agentId.value = first.id
            agentName.value = first.name
            return
        }
    } catch {
        // Fall through: the user can still pick an agent by hand.
    }
    noAgentOnline.value = true
}

// loadChildren fetches the direct children of one directory; the root is
// sent as an empty path.
async function loadChildren(path: string): Promise<SnapshotFileEntry[]> {
    const params = new URLSearchParams({ agent_id: agentId.value })
    if (path && path !== '/') params.set('path', path)
    const res = await api<ApiResponse<SnapshotBrowseResponse>>(`/api/v1/snapshots/${snapshotId.value}/browse?${params}`)
    const list = res.data.entries ?? []
    for (const e of list) known.set(e.path, e)
    return list
}

// browseTo makes path the top of the tree. It reports whether the folder
// listed anything, so openStart can step up from a single backed-up file.
async function browseTo(path: string, { quiet = false } = {}): Promise<boolean> {
    if (!agentId.value) return false
    browsing.value = true
    browseError.value = null
    try {
        const list = await loadChildren(path)
        if (quiet && list.length === 0) return false
        entries.value = list
        currentPath.value = path
        filter.value = ''
        if (route.query.path !== path) {
            router.replace({ query: { ...route.query, path: path === '/' ? undefined : path } })
        }
        return true
    } catch (e: any) {
        if (quiet) return false
        entries.value = []
        browseError.value = apiErrorMessage(e, t('snapshotBrowse.browseFailed'))
        return true
    } finally {
        browsing.value = false
    }
}

// openStart opens the snapshot at path; when that lists nothing (one backed-up
// file, or a path the snapshot does not hold) it steps up to the parent, then
// to the root.
async function openStart(path: string) {
    if (path !== '/') {
        if (await browseTo(path, { quiet: true })) return
        const parent = parentDir(path)
        if (parent !== '/' && await browseTo(parent, { quiet: true })) return
    }
    await browseTo('/')
}

function onAgentSelected(item: Record<string, unknown> | null) {
    agentName.value = (item?.name as string | undefined) ?? ''
    noAgentOnline.value = false
    offlineAgentName.value = ''
    browseTo(currentPath.value)
}

// ── Breadcrumbs ────────────────────────────────────────────────────────────
// Long paths keep the root and the last two folders visible; the folders in
// between go into a menu.
const crumbs = computed(() => pathCrumbs(currentPath.value))
const hiddenCrumbs = computed(() => (crumbs.value.length > 4 ? crumbs.value.slice(1, -2) : []))
const shownCrumbs = computed(() =>
    hiddenCrumbs.value.length ? [crumbs.value[0]!, ...crumbs.value.slice(-2)] : crumbs.value,
)

function openFolder(entry: SnapshotFileEntry) {
    browseTo(entry.path)
}

// ── Selection ─────────────────────────────────────────────────────────────
const selection = computed(() => {
    let files = 0
    let folders = 0
    let bytes = 0
    for (const p of selectedPaths.value) {
        const e = known.get(p)
        if (e?.type === 'dir') {
            folders++
        } else {
            files++
            bytes += e?.size ?? 0
        }
    }
    return { files, folders, bytes }
})

const singleSelected = computed(() =>
    selectedPaths.value.length === 1 ? known.get(selectedPaths.value[0]!) ?? null : null,
)

// download asks for a single-use download URL and hands it to the browser,
// which streams the file itself. A null entry downloads the whole snapshot.
async function download(entry: SnapshotFileEntry | null) {
    actionError.value = null
    try {
        const res = await api<ApiResponse<{ url: string }>>(`/api/v1/snapshots/${snapshotId.value}/download`, {
            method: 'POST',
            body: { path: entry?.path ?? '', type: entry?.type ?? 'dir', agent_id: agentId.value },
        })
        const a = document.createElement('a')
        a.href = res.data.url
        a.download = ''
        a.click()
    } catch (e: any) {
        actionError.value = apiErrorMessage(e, t('snapshotBrowse.downloadFailed'))
    }
}

onMounted(fetchSnapshot)

// Another snapshot opened from this page (a link, the browser history) reuses
// the page: start over with that snapshot.
watch(() => route.params.id, (id, old) => {
    if (!id || id === old) return
    snapshot.value = null
    agentId.value = ''
    agentName.value = ''
    offlineAgentName.value = ''
    noAgentOnline.value = false
    versionsOpen.value = false
    entries.value = []
    selectedPaths.value = []
    known.clear()
    fetchSnapshot()
})
</script>

<template>
    <div class="flex flex-col gap-6 p-4 sm:p-6">

        <!-- ── Header ─────────────────────────────────────────────────────── -->
        <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="flex min-w-0 items-center gap-3">
                <Button variant="ghost" size="icon" :aria-label="t('snapshotBrowse.backToSnapshots')" @click="router.push('/snapshots')">
                    <ArrowLeft class="w-4 h-4" />
                </Button>
                <div class="min-w-0">
                    <div v-if="loading" class="flex flex-col gap-1.5">
                        <Skeleton class="w-48 h-6" />
                        <Skeleton class="w-32 h-4" />
                    </div>
                    <template v-else-if="snapshot">
                        <div class="flex items-center gap-2.5 flex-wrap">
                            <h1 class="text-2xl font-semibold tracking-tight">
                                {{ t('snapshotBrowse.title', { id: snapshot.restic_snapshot_id.slice(0, 8) }) }}
                            </h1>
                            <Badge v-if="snapshot.is_imported" variant="outline">{{ t('snapshotBrowse.imported') }}</Badge>
                            <Badge v-if="snapshot.destination_deleted" variant="outline">{{ t('snapshotBrowse.destinationDeleted') }}</Badge>
                        </div>
                        <p class="mt-0.5 text-sm text-muted-foreground">
                            <span v-if="snapshot.policy_name">{{ snapshot.policy_name }} · </span>
                            {{ snapshot.destination_name }} ·
                            <TimeAgo :value="snapshot.created_at" mode="absolute" />
                            <span v-if="snapshot.hostname"> · {{ snapshot.hostname }}</span>
                        </p>
                    </template>
                </div>
            </div>

            <div v-if="!loading && snapshot && authStore.isAdmin && !snapshot.destination_deleted" class="flex items-center gap-2">
                <Button variant="outline" size="sm" :disabled="!agentId || browsing" @click="download(null)">
                    <Download class="w-4 h-4 mr-1.5" aria-hidden="true" />
                    {{ t('snapshotBrowse.downloadAllZip') }}
                </Button>
                <Button variant="outline" size="sm" @click="openRestore([])">
                    <ArchiveRestore class="w-4 h-4 mr-1.5" aria-hidden="true" />
                    {{ t('snapshotBrowse.restoreSnapshot') }}
                </Button>
            </div>
        </div>

        <Alert v-if="error" variant="destructive">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <!-- ── Deleted destination ─────────────────────────────────────── -->
        <div v-if="!loading && snapshot?.destination_deleted"
            class="flex flex-col items-center gap-3 rounded-md border p-10 text-center">
            <p class="font-medium">{{ t('snapshotBrowse.destDeletedTitle') }}</p>
            <p class="max-w-lg text-sm text-muted-foreground">
                {{ t('snapshotBrowse.destDeletedBody', { name: snapshot.destination_name }) }}
            </p>
            <Button v-if="authStore.isAdmin" size="sm" @click="openRestore([])">
                <ArchiveRestore class="w-4 h-4 mr-1.5" />
                {{ t('snapshotBrowse.restoreSnapshot') }}
            </Button>
        </div>

        <template v-else-if="!loading && snapshot">
            <!-- ── Agent ──────────────────────────────────────────────────── -->
            <div class="flex flex-col gap-2" role="group" aria-labelledby="browse-agent-label">
                <p id="browse-agent-label" class="text-sm font-medium">{{ t('snapshotBrowse.readWithAgent') }}</p>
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
                    <Button variant="outline" size="icon" :disabled="!agentId || browsing"
                        :aria-label="t('snapshotBrowse.reload')" :title="t('snapshotBrowse.reload')"
                        @click="browseTo(currentPath)">
                        <RefreshCw class="w-4 h-4" aria-hidden="true" />
                    </Button>
                </div>
                <p v-if="offlineAgentName && agentId" class="flex items-start gap-1.5 text-xs text-muted-foreground">
                    <Info class="mt-px size-3.5 shrink-0" aria-hidden="true" />
                    {{ t('snapshotBrowse.agentOfflineNote', { offline: offlineAgentName, agent: agentName }) }}
                </p>
            </div>

            <Alert v-if="actionError" variant="destructive">
                <AlertDescription>{{ actionError }}</AlertDescription>
            </Alert>

            <!-- ── No agent can read the repository ────────────────────────── -->
            <div v-if="!agentId"
                class="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-12 text-center">
                <ServerOff class="size-8 text-muted-foreground" aria-hidden="true" />
                <p class="font-medium">
                    {{ noAgentOnline ? t('snapshotBrowse.noAgentTitle') : t('snapshotBrowse.selectAgentTitle') }}
                </p>
                <p class="max-w-md text-sm text-muted-foreground">
                    {{ t('snapshotBrowse.selectAgentHint', { destination: snapshot.destination_name }) }}
                </p>
            </div>

            <!-- ── Files ──────────────────────────────────────────────────── -->
            <section v-else class="overflow-clip rounded-lg border bg-card shadow-xs" :aria-label="t('snapshotBrowse.filesLabel')">
                <!-- Path and filter -->
                <div class="flex flex-col gap-3 border-b px-3 py-3 sm:flex-row sm:items-center">
                    <div class="flex min-w-0 flex-1 items-center gap-1">
                        <Button variant="ghost" size="icon" class="size-8 shrink-0"
                            :disabled="currentPath === '/' || browsing"
                            :aria-label="t('snapshotBrowse.up')" :title="t('snapshotBrowse.up')"
                            @click="browseTo(parentDir(currentPath))">
                            <ArrowUp class="size-4" aria-hidden="true" />
                        </Button>
                        <Breadcrumb :aria-label="t('snapshotBrowse.pathLabel')" class="min-w-0">
                            <BreadcrumbList class="flex-nowrap gap-1 sm:gap-1.5">
                                <template v-for="(crumb, i) in shownCrumbs" :key="crumb.path">
                                    <BreadcrumbSeparator v-if="i > 0" />
                                    <BreadcrumbItem v-if="i === 1 && hiddenCrumbs.length">
                                        <DropdownMenu>
                                            <DropdownMenuTrigger
                                                class="flex size-7 items-center justify-center rounded-md hover:bg-muted"
                                                :aria-label="t('snapshotBrowse.morePath')">
                                                <BreadcrumbEllipsis class="size-7" />
                                            </DropdownMenuTrigger>
                                            <DropdownMenuContent align="start">
                                                <DropdownMenuItem v-for="h in hiddenCrumbs" :key="h.path" @select="browseTo(h.path)">
                                                    {{ h.name }}
                                                </DropdownMenuItem>
                                            </DropdownMenuContent>
                                        </DropdownMenu>
                                    </BreadcrumbItem>
                                    <BreadcrumbSeparator v-if="i === 1 && hiddenCrumbs.length" />
                                    <BreadcrumbItem class="min-w-0">
                                        <BreadcrumbPage v-if="i === shownCrumbs.length - 1"
                                            class="truncate font-medium" :title="currentPath">
                                            {{ crumb.name }}
                                        </BreadcrumbPage>
                                        <BreadcrumbLink v-else as-child>
                                            <button type="button" class="max-w-40 truncate rounded-sm px-0.5"
                                                :disabled="browsing" @click="browseTo(crumb.path)">
                                                {{ crumb.name }}
                                            </button>
                                        </BreadcrumbLink>
                                    </BreadcrumbItem>
                                </template>
                            </BreadcrumbList>
                        </Breadcrumb>
                    </div>
                    <div class="relative w-full sm:w-64">
                        <Search class="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
                            aria-hidden="true" />
                        <Input v-model="filter" type="search" class="h-9 pl-8"
                            :placeholder="t('snapshotBrowse.filterPlaceholder')"
                            :aria-label="t('snapshotBrowse.filterLabel')" :disabled="browsing || entries.length === 0" />
                    </div>
                </div>

                <!-- Listing -->
                <div v-if="browsing" class="flex flex-col gap-3 px-4 py-4" aria-busy="true">
                    <p class="text-sm text-muted-foreground">{{ t('snapshotBrowse.openingRepo') }}</p>
                    <Skeleton v-for="n in 6" :key="n" class="h-5" :style="{ width: `${85 - n * 9}%` }" />
                </div>
                <div v-else-if="browseError" class="flex flex-col items-center gap-3 px-6 py-10 text-center">
                    <p class="max-w-lg text-sm text-status-failing">{{ browseError }}</p>
                    <Button variant="outline" size="sm" @click="browseTo(currentPath)">
                        <RefreshCw class="size-4 mr-1.5" aria-hidden="true" />
                        {{ t('snapshotBrowse.retry') }}
                    </Button>
                </div>
                <p v-else-if="entries.length === 0" class="px-6 py-10 text-sm text-center text-muted-foreground">
                    {{ currentPath === '/' ? t('snapshotBrowse.empty') : t('snapshotBrowse.emptyFolder') }}
                </p>
                <SnapshotFileTree
                    v-else
                    v-model="selectedPaths"
                    :entries="entries"
                    :load-children="loadChildren"
                    :selectable="authStore.isAdmin"
                    :downloadable="authStore.isAdmin"
                    :versioned="authStore.isAdmin"
                    openable
                    :filter="filter"
                    :label="t('snapshotBrowse.treeLabel', { path: currentPath })"
                    class="max-h-[calc(100dvh-22rem)] min-h-48 overflow-y-auto"
                    @download="download"
                    @open="openFolder"
                    @versions="openVersions"
                />

                <!-- Selection bar -->
                <div v-if="selectedPaths.length > 0"
                    class="sticky bottom-0 z-20 flex items-center gap-2 border-t bg-muted/95 px-3 py-2.5 backdrop-blur supports-[backdrop-filter]:bg-muted/80 sm:gap-3"
                    role="region" :aria-label="t('snapshotBrowse.selectionLabel')">
                    <p class="min-w-0 flex-1 truncate text-sm" aria-live="polite">
                        <span class="font-medium">{{ t('snapshotBrowse.selectedCount', selectedPaths.length) }}</span>
                        <span class="hidden text-muted-foreground sm:inline">
                            <template v-if="selection.files"> · {{ t('snapshotBrowse.selectedFiles', { n: selection.files, size: formatBytes(selection.bytes) }, selection.files) }}</template>
                            <template v-if="selection.folders"> · {{ t('snapshotBrowse.selectedFolders', selection.folders) }}</template>
                        </span>
                    </p>
                    <div class="flex shrink-0 items-center gap-1.5 sm:gap-2">
                        <!-- On phones the secondary actions keep only their icon. -->
                        <Button variant="ghost" size="sm" :aria-label="t('snapshotBrowse.clearSelection')"
                            @click="selectedPaths = []">
                            <X class="size-4" aria-hidden="true" />
                            <span class="hidden sm:inline">{{ t('snapshotBrowse.clearSelection') }}</span>
                        </Button>
                        <Button v-if="singleSelected?.type === 'file'" variant="outline" size="sm"
                            :aria-label="t('fileTree.versions')" @click="openVersions(singleSelected)">
                            <History class="size-4" aria-hidden="true" />
                            <span class="hidden sm:inline">{{ t('fileTree.versions') }}</span>
                        </Button>
                        <Button v-if="singleSelected" variant="outline" size="sm"
                            :aria-label="singleSelected.type === 'dir' ? t('fileTree.downloadAsZip') : t('fileTree.download')"
                            @click="download(singleSelected)">
                            <Download class="size-4" aria-hidden="true" />
                            <span class="hidden sm:inline">{{ singleSelected.type === 'dir' ? t('fileTree.downloadAsZip') : t('fileTree.download') }}</span>
                        </Button>
                        <Button size="sm" @click="openRestore(selectedPaths)">
                            <ArchiveRestore class="size-4" aria-hidden="true" />
                            <span class="sm:hidden">{{ t('snapshotBrowse.restoreShort') }}</span>
                            <span class="hidden sm:inline">{{ t('snapshotBrowse.restoreSelected') }}</span>
                        </Button>
                    </div>
                </div>
            </section>
        </template>

        <FileVersions
            v-if="authStore.isAdmin"
            :open="versionsOpen"
            :snapshot="snapshot"
            :path="versionsPath"
            :agent-id="agentId"
            @update:open="versionsOpen = $event"
            @restore="restoreVersion"
        />

        <RestoreSheet
            v-if="authStore.isAdmin"
            :open="restoreOpen"
            :snapshot="restoreFrom ?? snapshot"
            :preset-paths="restorePaths"
            :preset-agent="agentId ? { id: agentId, name: agentName } : null"
            @update:open="restoreOpen = $event"
        />
    </div>
</template>
