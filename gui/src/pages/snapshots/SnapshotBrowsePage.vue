<script setup lang="ts">
// SnapshotBrowsePage — file browser for one snapshot.
//
// The tree lists the snapshot one directory at a time through an agent that
// can reach its repository (the snapshot's own agent by default; any other
// online agent can be chosen, e.g. when the original machine is gone).
// Admins can download a file, or a directory as a ZIP archive, and restore a
// selection.

import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArchiveRestore, Download, Loader2, RefreshCw } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import RestoreSheet from '@/components/snapshots/RestoreSheet.vue'
import SnapshotFileTree from '@/components/snapshots/SnapshotFileTree.vue'
import { formatDateTime } from '@/lib/format'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, Snapshot, SnapshotBrowseResponse, SnapshotFileEntry } from '@/types'
import PageHeader from '@/components/shared/PageHeader.vue'
import type { PageAction } from '@/components/shared/pageActions'
import { usePageTitle } from '@/composables/usePageTitle'

defineOptions({ inheritAttrs: false })

const route = useRoute()
const authStore = useAuthStore()
const { t } = useI18n()
const snapshotId = route.params.id as string

const snapshot = ref<Snapshot | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)

// The agent that reads the repository.
const agentId = ref('')
const agentName = ref('')

const entries = ref<SnapshotFileEntry[]>([])
const browsing = ref(false)
const browseError = ref<string | null>(null)
const selectedPaths = ref<string[]>([])

const downloadError = ref<string | null>(null)
const restoreOpen = ref(false)

usePageTitle(() => snapshot.value?.restic_snapshot_id.slice(0, 8))

// Restoring the selection is the page's main action.
const headerActions = computed<PageAction[]>(() => {
    const snap = snapshot.value
    if (!snap || loading.value || !authStore.isAdmin || snap.destination_deleted) return []
    return [
        { key: 'download-all', label: t('snapshotBrowse.downloadAllZip'), icon: Download,
            disabled: !agentId.value || browsing.value, onSelect: () => download(null) },
        { key: 'restore-selected', kind: 'primary', icon: ArchiveRestore,
            label: selectedPaths.value.length > 0
                ? t('snapshotBrowse.restoreSelectedCount', { n: selectedPaths.value.length })
                : t('snapshotBrowse.restoreSelected'),
            disabled: selectedPaths.value.length === 0, onSelect: () => { restoreOpen.value = true } },
    ]
})

async function fetchSnapshot() {
    loading.value = true
    error.value = null
    try {
        const res = await api<ApiResponse<Snapshot>>(`/api/v1/snapshots/${snapshotId}`)
        snapshot.value = res.data
        // An imported snapshot has no agent: the user picks one first.
        agentId.value = res.data.agent_id
        agentName.value = res.data.agent_name
        // A deleted destination's credentials were erased: there is nothing
        // to browse with, only a full restore with re-entered credentials.
        if (!res.data.destination_deleted) await browseRoot()
    } catch (e: any) {
        error.value = apiErrorMessage(e, t('snapshotBrowse.loadFailed'))
    } finally {
        loading.value = false
    }
}

// loadChildren fetches the direct children of one directory; an empty path
// lists the snapshot root.
async function loadChildren(path: string): Promise<SnapshotFileEntry[]> {
    const params = new URLSearchParams({ agent_id: agentId.value })
    if (path) params.set('path', path)
    const res = await api<ApiResponse<SnapshotBrowseResponse>>(`/api/v1/snapshots/${snapshotId}/browse?${params}`)
    return res.data.entries ?? []
}

async function browseRoot() {
    if (!agentId.value) return
    browsing.value = true
    browseError.value = null
    try {
        entries.value = await loadChildren('')
        selectedPaths.value = []
    } catch (e: any) {
        entries.value = []
        browseError.value = apiErrorMessage(e, t('snapshotBrowse.browseFailed'))
    } finally {
        browsing.value = false
    }
}

function onAgentSelected(item: Record<string, unknown> | null) {
    agentName.value = (item?.name as string | undefined) ?? ''
    browseRoot()
}

// download asks for a single-use download URL and hands it to the browser,
// which streams the file itself. A null entry downloads the whole snapshot.
async function download(entry: SnapshotFileEntry | null) {
    downloadError.value = null
    try {
        const res = await api<ApiResponse<{ url: string }>>(`/api/v1/snapshots/${snapshotId}/download`, {
            method: 'POST',
            body: { path: entry?.path ?? '', type: entry?.type ?? 'dir', agent_id: agentId.value },
        })
        const a = document.createElement('a')
        a.href = res.data.url
        a.download = ''
        a.click()
    } catch (e: any) {
        downloadError.value = apiErrorMessage(e, t('snapshotBrowse.downloadFailed'))
    }
}

onMounted(fetchSnapshot)
</script>

<template>
    <div class="flex flex-col gap-6 p-6">

        <!-- ── Header ─────────────────────────────────────────────────────── -->
        <PageHeader :title="snapshot ? t('snapshotBrowse.title', { id: snapshot.restic_snapshot_id.slice(0, 8) }) : undefined"
            :loading="loading" back="/snapshots" :back-label="t('snapshotBrowse.backToSnapshots')"
            :actions="headerActions">
            <template v-if="snapshot" #status>
                <Badge v-if="snapshot.is_imported" variant="outline">{{ t('snapshotBrowse.imported') }}</Badge>
                <Badge v-if="snapshot.destination_deleted" variant="outline">{{ t('snapshotBrowse.destinationDeleted') }}</Badge>
            </template>
            <template v-if="snapshot" #description>
                <span v-if="snapshot.policy_name">{{ snapshot.policy_name }} · </span>
                {{ snapshot.destination_name }} · {{ formatDateTime(snapshot.created_at) }}
                <span v-if="snapshot.hostname"> · {{ snapshot.hostname }}</span>
            </template>
        </PageHeader>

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
            <Button v-if="authStore.isAdmin" size="sm" @click="restoreOpen = true">
                <ArchiveRestore class="w-4 h-4 mr-1.5" />
                {{ t('snapshotBrowse.restoreSnapshot') }}
            </Button>
        </div>

        <template v-else-if="!loading && snapshot">
            <!-- ── Agent ──────────────────────────────────────────────────── -->
            <div class="flex flex-wrap items-end gap-2">
                <div class="w-72">
                    <p class="text-xs text-muted-foreground uppercase tracking-wide mb-1">{{ t('snapshotBrowse.readWithAgent') }}</p>
                    <AsyncCombobox
                        endpoint="/api/v1/agents?status=online"
                        :model-value="agentId"
                        :initial-label="agentName"
                        :placeholder="t('snapshotBrowse.selectAgent')"
                        @update:model-value="agentId = $event"
                        @update:item="onAgentSelected"
                    />
                </div>
                <Button variant="outline" size="icon" :disabled="!agentId || browsing" @click="browseRoot">
                    <RefreshCw class="w-4 h-4" />
                </Button>
            </div>

            <Alert v-if="browseError || downloadError" variant="destructive">
                <AlertDescription>{{ browseError ?? downloadError }}</AlertDescription>
            </Alert>

            <!-- ── Files ──────────────────────────────────────────────────── -->
            <div class="border rounded-md">
                <p v-if="!agentId" class="p-6 text-sm text-center text-muted-foreground">
                    {{ t('snapshotBrowse.selectAgentHint') }}
                </p>
                <div v-else-if="browsing" class="flex items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
                    <Loader2 class="w-4 h-4 animate-spin" />
                    {{ t('snapshotBrowse.openingRepo') }}
                </div>
                <p v-else-if="entries.length === 0 && !browseError" class="p-6 text-sm text-center text-muted-foreground">
                    {{ t('snapshotBrowse.empty') }}
                </p>
                <SnapshotFileTree
                    v-else-if="entries.length > 0"
                    v-model="selectedPaths"
                    :entries="entries"
                    :load-children="loadChildren"
                    :selectable="authStore.isAdmin"
                    :downloadable="authStore.isAdmin"
                    class="max-h-[calc(100vh-18rem)] overflow-y-auto py-1"
                    @download="download"
                />
            </div>
        </template>

        <RestoreSheet
            v-if="authStore.isAdmin"
            :open="restoreOpen"
            :snapshot="snapshot"
            :preset-paths="selectedPaths"
            :preset-agent="agentId ? { id: agentId, name: agentName } : null"
            @update:open="restoreOpen = $event"
        />
    </div>
</template>
