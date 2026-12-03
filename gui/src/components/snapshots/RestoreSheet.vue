<script setup lang="ts">
/**
 * RestoreSheet is the restore wizard: What (the snapshot, and everything in it
 * or a selection), Where (the agent, a folder or the original location),
 * How (overwrite mode, exact match, verify) and Review (a dry run of the very
 * same request), then Start. Once started, the sheet follows the job live.
 */
import { ref, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useForm, useField } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { z } from 'zod'
import {
    Sheet,
    SheetContent,
    SheetDescription,
    SheetFooter,
    SheetHeader,
    SheetTitle,
} from '@/components/ui/sheet'
import {
    Stepper,
    StepperIndicator,
    StepperItem,
    StepperSeparator,
    StepperTitle,
    StepperTrigger,
} from '@/components/ui/stepper'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from '@/components/ui/select'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import {
    Field,
    FieldContent,
    FieldDescription,
    FieldError,
    FieldGroup,
    FieldLabel,
    FieldLegend,
    FieldSet,
} from '@/components/ui/field'
import { AlertCircle, Check, ChevronLeft, ChevronRight, Loader2, RotateCw, TriangleAlert } from '@lucide/vue'
import { Separator } from '@/components/ui/separator'
import ChoiceCard from '@/components/shared/ChoiceCard.vue'
import SnapshotFileTree from '@/components/snapshots/SnapshotFileTree.vue'
import { toast } from '@/composables/useToast'
import RestorePreviewSummary from '@/components/snapshots/RestorePreviewSummary.vue'
import RestoreProgress from '@/components/snapshots/RestoreProgress.vue'
import { api, apiErrorMessage } from '@/services/api'
import { formatBytes, formatCount, formatDateTime } from '@/lib/format'
import { commonDir, isPathSelected } from '@/lib/snapshotTree'
import {
    IN_PLACE,
    OVERWRITE_MODES,
    exactMatchAllowed,
    overwriteKey,
    previewFiles,
    previewTotal,
    restoreRequestBody,
} from '@/lib/restore'
import type {
    Agent,
    ApiResponse,
    OverwriteMode,
    RestorePreview,
    RestoreResponse,
    Snapshot,
    SnapshotFileEntry,
} from '@/types'

// ---------------------------------------------------------------------------
// Props & emits
// ---------------------------------------------------------------------------

const props = defineProps<{
    open: boolean
    snapshot: Snapshot | null
    // presetPaths and presetAgent carry a selection made in the snapshot
    // browser: those paths are restored and the sheet does not browse again.
    presetPaths?: string[]
    presetAgent?: { id: string; name: string } | null
}>()

const emit = defineEmits<{
    'update:open': [value: boolean]
}>()

const { t } = useI18n()
const router = useRouter()

// ---------------------------------------------------------------------------
// Steps
// ---------------------------------------------------------------------------

const STEPS = ['what', 'where', 'how', 'review'] as const
const REVIEW = STEPS.length

const step = ref(1)
// reached is the furthest step the user got to with every step before it
// valid. A later step stays closed until Next validates the way there, and
// changing an answer closes the steps after the current one again.
const reached = ref(1)
const phase = ref<'wizard' | 'running'>('wizard')
const jobId = ref('')

// The snapshot being restored: the one the sheet was opened with, or another
// snapshot of the same policy picked in the first step.
const current = ref<Snapshot | null>(null)
const siblings = ref<Snapshot[]>([])

// ---------------------------------------------------------------------------
// Form (the fields that need validation)
// ---------------------------------------------------------------------------

// A snapshot whose destination was deleted: Arkeep erased the destination's
// credentials, so they must be entered again for this one restore (they are
// not saved), and only a full restore is possible.
const destinationDeleted = computed(() => !!current.value?.destination_deleted)
const destinationType = computed(() => current.value?.destination_type ?? '')
const repoPasswordRequired = computed(() => !!current.value?.repo_password_required)

const schema = toTypedSchema(
    z.object({
        agent_id: z.string().min(1, { error: () => t('restoreSheet.agentRequired') }),
        restore_mode: z.enum(['custom', 'inplace']),
        target_path: z.string().optional(),
        access_key: z.string().optional(),
        secret_key: z.string().optional(),
        cred_user: z.string().optional(),
        cred_password: z.string().optional(),
        private_key: z.string().optional(),
        repo_password: z.string().optional(),
    }).superRefine((data, ctx) => {
        if (data.restore_mode === 'custom' && (!data.target_path || !data.target_path.trim())) {
            ctx.addIssue({
                code: 'custom',
                path: ['target_path'],
                message: t('restoreSheet.targetPathRequired'),
            })
        }
        if (!destinationDeleted.value) return
        if (destinationType.value === 's3') {
            if (!data.access_key?.trim()) {
                ctx.addIssue({ code: 'custom', path: ['access_key'], message: t('restoreSheet.accessKeyRequired') })
            }
            if (!data.secret_key?.trim()) {
                ctx.addIssue({ code: 'custom', path: ['secret_key'], message: t('restoreSheet.secretKeyRequired') })
            }
        }
        if (repoPasswordRequired.value && !data.repo_password) {
            ctx.addIssue({ code: 'custom', path: ['repo_password'], message: t('restoreSheet.repoPasswordRequired') })
        }
    })
)

const { resetForm, setValues, validateField } = useForm({
    validationSchema: schema,
    initialValues: {
        agent_id: '',
        restore_mode: 'custom' as const,
        target_path: '/tmp/arkeep-restore',
        access_key: '',
        secret_key: '',
        cred_user: '',
        cred_password: '',
        private_key: '',
        repo_password: '',
    },
})

const { value: agentId, errorMessage: agentError } = useField<string>('agent_id')
const { value: restoreMode } = useField<'custom' | 'inplace'>('restore_mode')
const { value: targetPath, errorMessage: targetPathError } = useField<string>('target_path')
const { value: accessKey, errorMessage: accessKeyError } = useField<string>('access_key')
const { value: secretKey, errorMessage: secretKeyError } = useField<string>('secret_key')
const { value: credUser } = useField<string>('cred_user')
const { value: credPassword } = useField<string>('cred_password')
const { value: privateKey } = useField<string>('private_key')
const { value: repoPassword, errorMessage: repoPasswordError } = useField<string>('repo_password')

// What, and how: plain state, nothing to validate field by field.
const scope = ref<'all' | 'selected'>('all')
const selectedPaths = ref<string[]>([])
const whatError = ref('')
const overwrite = ref<OverwriteMode>('always')
const exactMatch = ref(false)
const verify = ref(false)

// suppliedCredentials builds the credentials JSON for a deleted destination,
// with the same keys the destination form stores for each type.
function suppliedCredentials(): Record<string, string> {
    switch (destinationType.value) {
        case 's3':
            return { access_key: accessKey.value ?? '', secret_key: secretKey.value ?? '' }
        case 'sftp':
            return { password: credPassword.value ?? '', private_key: privateKey.value ?? '' }
        case 'rest':
            return { user: credUser.value ?? '', password: credPassword.value ?? '' }
        default:
            return {}
    }
}

// resolvedTargetPath is what gets sent to the API.
// In-place restore uses "/" so restic writes files back to their original paths.
const resolvedTargetPath = computed(() =>
    restoreMode.value === 'inplace' ? IN_PLACE : targetPath.value?.trim() ?? ''
)

const includePaths = computed(() => (scope.value === 'selected' ? selectedPaths.value : []))

// requestBody is the one request the preview and the restore both send.
const requestBody = computed(() =>
    restoreRequestBody({
        agentId: agentId.value ?? '',
        targetPath: resolvedTargetPath.value,
        includePaths: includePaths.value,
        overwrite: overwrite.value,
        exactMatch: exactMatch.value,
        verify: verify.value,
        ...(destinationDeleted.value && { credentials: suppliedCredentials() }),
        ...(destinationDeleted.value && repoPasswordRequired.value && { repoPassword: repoPassword.value }),
    }),
)

const canExactMatch = computed(() => exactMatchAllowed(resolvedTargetPath.value, includePaths.value))

// selectedAgent holds the full Agent object for the currently selected agent_id.
// Updated via the AsyncCombobox update:item emit.
const selectedAgent = ref<Agent | null>(null)
const agentName = computed(() =>
    selectedAgent.value?.name
    ?? (agentId.value === props.presetAgent?.id ? props.presetAgent?.name : undefined)
    ?? (agentId.value === current.value?.agent_id ? current.value?.agent_name : undefined)
    ?? '',
)

function onAgentSelected(item: Record<string, unknown> | null) {
    selectedAgent.value = item as Agent | null
}

// In-place restore is not supported on Windows: restic reconstructs paths
// from root which produces invalid paths (e.g. \C\Users\...) on Windows.
const inplaceDisabled = computed(() =>
    selectedAgent.value?.os === 'windows'
)

// defaultTargetPath returns the OS-appropriate default restore path.
// On Windows, C:\Users\Public is writable by all users without elevation.
// On Linux/macOS, /tmp/arkeep-restore is the standard temp location.
const defaultTargetPath = computed(() =>
    selectedAgent.value?.os === 'windows'
        ? 'C:\\Users\\Public\\arkeep-restore'
        : '/tmp/arkeep-restore'
)

// ---------------------------------------------------------------------------
// File tree (What step)
// ---------------------------------------------------------------------------

const treeEntries = ref<SnapshotFileEntry[]>([])
const treeLoading = ref(false)
const treeError = ref<string | null>(null)
// known holds every entry listed so far, to size the selection.
const known = new Map<string, SnapshotFileEntry>()

const presetSelection = computed(() => (props.presetPaths?.length ?? 0) > 0)

// loadChildren fetches the direct children of one directory within the snapshot.
// An empty path lists the snapshot root.
async function loadChildren(path: string): Promise<SnapshotFileEntry[]> {
    if (!current.value) return []
    const params = new URLSearchParams()
    if (path && path !== '/') params.set('path', path)
    // An imported snapshot has no policy, so the server cannot work out which
    // agent to run the listing on: the selected target agent is used instead.
    if (agentId.value) params.set('agent_id', agentId.value)
    const query = params.size > 0 ? `?${params}` : ''
    const res = await api<{ data: { entries: SnapshotFileEntry[] } }>(
        `/api/v1/snapshots/${current.value.id}/browse${query}`,
    )
    const entries = res.data.entries ?? []
    for (const e of entries) known.set(e.path, e)
    return entries
}

// openTree lists the backed-up folder (where the snapshot browser opens),
// or the snapshot root when that fails.
async function openTree() {
    if (!current.value) return
    treeLoading.value = true
    treeError.value = null
    const start = commonDir(current.value.paths ?? [])
    try {
        let entries = start !== '/' ? await loadChildren(start).catch(() => []) : []
        if (entries.length === 0) entries = await loadChildren('')
        treeEntries.value = entries
    } catch (e: any) {
        treeError.value = apiErrorMessage(e, t('restoreSheet.browseFailed'))
    } finally {
        treeLoading.value = false
    }
}

const selectionSummary = computed(() => {
    let files = 0
    let folders = 0
    let bytes = 0
    for (const p of selectedPaths.value) {
        const e = known.get(p)
        if (e?.type === 'dir') folders++
        else if (e) {
            files++
            bytes += e.size
        }
    }
    return { files, folders, bytes, unknown: selectedPaths.value.length - files - folders }
})

watch(scope, (s) => {
    whatError.value = ''
    if (s === 'selected' && !presetSelection.value && treeEntries.value.length === 0 && !treeLoading.value) void openTree()
})

// ---------------------------------------------------------------------------
// Preview (Review step)
// ---------------------------------------------------------------------------

const preview = ref<RestorePreview | null>(null)
const previewFor = ref('')
const previewLoading = ref(false)
const previewError = ref<string | null>(null)
const confirmText = ref('')
const starting = ref(false)
const startError = ref<string | null>(null)

const requestKey = computed(() => JSON.stringify([current.value?.id, requestBody.value]))

async function runPreview() {
    if (!current.value) return
    const key = requestKey.value
    previewLoading.value = true
    previewError.value = null
    try {
        const res = await api<ApiResponse<RestorePreview>>(
            `/api/v1/snapshots/${current.value.id}/restore/preview`,
            { method: 'POST', body: JSON.stringify(requestBody.value) },
        )
        if (key !== requestKey.value) return
        preview.value = res.data
        previewFor.value = key
    } catch (e: any) {
        if (key !== requestKey.value) return
        preview.value = null
        previewError.value = apiErrorMessage(e, t('restoreSheet.review.previewFailed'))
    } finally {
        if (key === requestKey.value) previewLoading.value = false
    }
}

const previewReady = computed(() => !!preview.value && previewFor.value === requestKey.value)
const deletes = computed(() => (previewReady.value ? previewFiles(preview.value!, 'deleted') : null))

// A restore that deletes files asks for a typed word first. Without a preview
// the number is unknown, so an exact match always asks.
const needsConfirm = computed(() => exactMatch.value && (deletes.value === null || deletes.value > 0))
const confirmWord = computed(() => t('restoreSheet.review.confirmWord'))
const confirmed = computed(() => !needsConfirm.value || confirmText.value.trim().toLowerCase() === confirmWord.value.toLowerCase())
// A preview that finds nothing to restore ends the way: the restore would fail.
const nothingToRestore = computed(() => previewReady.value && previewTotal(preview.value!) === 0)
const canStart = computed(() =>
    !starting.value && !previewLoading.value && (previewReady.value || !!previewError.value)
    && !nothingToRestore.value && confirmed.value)

// ---------------------------------------------------------------------------
// Navigation
// ---------------------------------------------------------------------------

async function validateStep(n: number): Promise<boolean> {
    if (n === 1) {
        if (scope.value === 'selected' && selectedPaths.value.length === 0) {
            whatError.value = t('restoreSheet.what.pickAtLeastOne')
            return false
        }
        return true
    }
    if (n === 2) {
        const fields = ['agent_id', 'target_path', ...(destinationDeleted.value ? ['access_key', 'secret_key', 'repo_password'] : [])]
        const results = await Promise.all(fields.map((f) => validateField(f as 'agent_id')))
        return results.every((r) => r.valid)
    }
    return true
}

async function next() {
    if (phase.value !== 'wizard') return
    if (step.value >= REVIEW) {
        await start()
        return
    }
    if (!(await validateStep(step.value))) return
    step.value++
    reached.value = Math.max(reached.value, step.value)
}

// Enter in a field moves on; starting the restore always takes the button.
function onSubmit() {
    if (step.value < REVIEW) void next()
}

function back() {
    if (step.value > 1) step.value--
}

// Entering the review runs the dry run, unless it already ran for this request.
watch(step, (s) => {
    if (s === REVIEW && !previewLoading.value && previewFor.value !== requestKey.value) void runPreview()
})

// Changing an answer closes the steps after the current one, and drops an
// exact match the new target cannot have.
watch(requestKey, () => {
    if (phase.value !== 'wizard') return
    reached.value = step.value
    confirmText.value = ''
})
watch(canExactMatch, (ok) => {
    if (!ok) exactMatch.value = false
})

async function start() {
    if (!current.value || !canStart.value) return
    starting.value = true
    startError.value = null
    try {
        const res = await api<ApiResponse<RestoreResponse>>(
            `/api/v1/snapshots/${current.value.id}/restore`,
            { method: 'POST', body: JSON.stringify(requestBody.value) },
        )
        jobId.value = res.data.job_id
        phase.value = 'running'
        toast.success(t('toast.restoreStarted'))
    } catch (e: any) {
        startError.value = apiErrorMessage(e, t('restoreSheet.startFailed'))
    } finally {
        starting.value = false
    }
}

function openJob() {
    emit('update:open', false)
    router.push({ name: 'job-detail', params: { id: jobId.value } })
}

// ---------------------------------------------------------------------------
// Opening and closing
// ---------------------------------------------------------------------------

function resetAll() {
    step.value = 1
    reached.value = 1
    phase.value = 'wizard'
    jobId.value = ''
    scope.value = presetSelection.value ? 'selected' : 'all'
    selectedPaths.value = props.presetPaths ? [...props.presetPaths] : []
    whatError.value = ''
    overwrite.value = 'always'
    exactMatch.value = false
    verify.value = false
    treeEntries.value = []
    treeError.value = null
    known.clear()
    preview.value = null
    previewFor.value = ''
    previewError.value = null
    previewLoading.value = false
    confirmText.value = ''
    startError.value = null
}

// loadSiblings lists the other snapshots of the same policy on the same
// destination, newest first, for the snapshot picker.
async function loadSiblings(s: Snapshot) {
    siblings.value = []
    if (!s.policy_id || s.destination_deleted) return
    try {
        const params = new URLSearchParams({ policy_id: s.policy_id, destination_id: s.destination_id, limit: '100' })
        const res = await api<ApiResponse<{ items: Snapshot[] }>>(`/api/v1/snapshots?${params}`)
        // The list filters by policy only: a policy can back up to several
        // destinations.
        const items = (res.data?.items ?? []).filter((i) => i.destination_id === s.destination_id)
        siblings.value = items.some((i) => i.id === s.id) ? items : [s, ...items]
    } catch {
        // The picker falls back to this one snapshot.
    }
}

// Reset the wizard when the sheet opens; pre-select the snapshot's original agent.
watch(
    () => props.open,
    (isOpen) => {
        if (!isOpen) {
            selectedAgent.value = null
            return
        }
        current.value = props.snapshot
        resetForm()
        setValues({
            agent_id: props.presetAgent?.id || props.snapshot?.agent_id || '',
            restore_mode: 'custom',
            target_path: '/tmp/arkeep-restore',
        })
        // resetForm restores the initial (empty) credential values, so nothing
        // typed for a previous snapshot survives into this one.
        resetAll()
        if (props.snapshot) void loadSiblings(props.snapshot)
    },
)

function pickSnapshot(id: unknown) {
    const s = siblings.value.find((x) => x.id === id)
    if (!s || s.id === current.value?.id) return
    current.value = s
    treeEntries.value = []
    known.clear()
    if (scope.value === 'selected' && !presetSelection.value) {
        selectedPaths.value = []
        void openTree()
    }
}

// When the selected agent changes, update the default target path if the user
// has not yet customised it, and reset in-place mode on Windows agents.
watch(selectedAgent, (agent) => {
    // Reset to custom mode if a Windows agent is selected while in-place is active.
    if (agent?.os === 'windows' && restoreMode.value === 'inplace') {
        restoreMode.value = 'custom'
    }

    // Update target path only when it still matches a known default so we
    // don't overwrite a path the user has already typed.
    const current = targetPath.value?.trim()
    const isDefault =
        current === '/tmp/arkeep-restore' ||
        current === 'C:\\Users\\Public\\arkeep-restore' ||
        !current

    if (isDefault) {
        targetPath.value = agent?.os === 'windows'
            ? 'C:\\Users\\Public\\arkeep-restore'
            : '/tmp/arkeep-restore'
    }
})

function onOpenChange(value: boolean) {
    if (!value) {
        resetForm()
        resetAll()
    }
    emit('update:open', value)
}

// ---------------------------------------------------------------------------
// Display
// ---------------------------------------------------------------------------

function snapshotLabel(s: Snapshot): string {
    return t('restoreSheet.what.snapshotOption', { date: formatDateTime(s.created_at), id: s.restic_snapshot_id.slice(0, 8) })
}

const subtitle = computed(() => {
    const s = current.value
    if (!s) return ''
    const name = s.policy_name || s.hostname || s.agent_name || ''
    return name
        ? t('restoreSheet.subtitle', { name, snapshot: snapshotLabel(s) })
        : snapshotLabel(s)
})

const wholeSize = computed(() => {
    const sum = current.value?.summary
    return sum ? t('restoreSheet.what.allSize', { files: formatCount(sum.total_files_processed), size: formatBytes(sum.total_bytes_processed) }, sum.total_files_processed) : ''
})

const targetLabel = computed(() =>
    resolvedTargetPath.value === IN_PLACE ? t('restoreSheet.review.originalTarget') : resolvedTargetPath.value,
)

const howLabel = computed(() => {
    const parts = [t(`restoreSheet.how.overwrite.${overwriteKey(overwrite.value)}.title`)]
    if (exactMatch.value) parts.push(t('restoreSheet.review.exactMatchOn'))
    if (verify.value) parts.push(t('restoreSheet.review.verifyOn'))
    return parts.join(t('common.listSeparator'))
})

const primaryLabel = computed(() => {
    if (step.value === REVIEW) return starting.value ? t('restoreSheet.starting') : t('restoreSheet.startRestore')
    if (step.value === REVIEW - 1) return t('restoreSheet.reviewRestore')
    return t('restoreSheet.next')
})

// Selected rows that sit inside a selected folder are selected already.
const presetList = computed(() => (props.presetPaths ?? []).filter((p, _, all) => !all.some((o) => o !== p && isPathSelected(p, [o]))))
</script>

<template>
    <Sheet :open="props.open" @update:open="onOpenChange">
        <SheetContent class="flex w-full flex-col gap-0 sm:max-w-xl">
            <SheetHeader class="gap-1 border-b pb-4">
                <SheetTitle>{{ t('restoreSheet.title') }}</SheetTitle>
                <SheetDescription class="truncate">{{ subtitle }}</SheetDescription>

                <Stepper v-if="phase === 'wizard'" v-model="step" :linear="false"
                    class="mt-3 w-full items-center" :aria-label="t('restoreSheet.steps.label')">
                    <StepperItem v-for="(name, i) in STEPS" :key="name" :step="i + 1"
                        :completed="i + 1 < step" :disabled="i + 1 > reached"
                        class="relative flex-1 last:flex-none">
                        <StepperTrigger class="shrink-0">
                            <StepperIndicator>
                                <Check v-if="i + 1 < step" class="size-3.5" aria-hidden="true" />
                                <span v-else>{{ i + 1 }}</span>
                            </StepperIndicator>
                            <StepperTitle class="hidden sm:block group-data-[state=active]:block"
                                :class="i + 1 === step ? 'text-foreground' : 'text-muted-foreground'">
                                {{ t(`restoreSheet.steps.${name}`) }}
                            </StepperTitle>
                        </StepperTrigger>
                        <StepperSeparator v-if="i < STEPS.length - 1" class="mx-1 h-px min-w-3 flex-1" />
                    </StepperItem>
                </Stepper>
            </SheetHeader>

            <form class="flex-1 overflow-y-auto px-4 py-5" novalidate @submit.prevent="onSubmit">

                <!-- Live status once started -->
                <RestoreProgress v-if="phase === 'running'" :job-id="jobId" :agent-name="agentName" :target="targetLabel" />

                <FieldGroup v-else class="gap-6">

                    <!-- 1. What -->
                    <template v-if="step === 1">
                        <FieldSet class="min-w-0 gap-3">
                            <FieldLegend variant="label" class="mb-0">{{ t('restoreSheet.what.snapshot') }}</FieldLegend>
                            <Select v-if="siblings.length > 1" :model-value="current?.id" @update:model-value="pickSnapshot">
                                <SelectTrigger id="restore-snapshot" class="w-full" :aria-label="t('restoreSheet.what.snapshot')">
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem v-for="s in siblings" :key="s.id" :value="s.id">{{ snapshotLabel(s) }}</SelectItem>
                                </SelectContent>
                            </Select>
                            <p v-else-if="current" class="rounded-md border bg-muted/40 px-3 py-2 text-sm">{{ snapshotLabel(current) }}</p>
                            <FieldDescription v-if="current?.destination_name">
                                {{ t('restoreSheet.what.snapshotFrom', { destination: current.destination_name }) }}
                            </FieldDescription>
                        </FieldSet>

                        <FieldSet class="min-w-0 gap-3">
                            <FieldLegend variant="label" class="mb-0">{{ t('restoreSheet.what.scope') }}</FieldLegend>
                            <div class="grid gap-2">
                                <ChoiceCard v-model="scope" name="restore-scope" value="all"
                                    :title="t('restoreSheet.what.all')" :description="wholeSize || undefined" />
                                <ChoiceCard v-model="scope" name="restore-scope" value="selected"
                                    :disabled="destinationDeleted"
                                    :title="t('restoreSheet.what.selected')"
                                    :description="destinationDeleted ? t('restoreSheet.what.deletedOnlyAll')
                                        : presetSelection ? t('restoreSheet.what.selectedFromBrowser', { n: presetList.length }, presetList.length)
                                            : t('restoreSheet.what.selectedHelp')" />
                            </div>

                            <template v-if="scope === 'selected'">
                                <ul v-if="presetSelection" class="max-h-48 overflow-y-auto rounded-md border bg-card p-2 font-mono text-xs"
                                    :aria-label="t('restoreSheet.what.selected')">
                                    <li v-for="path in presetList" :key="path" class="truncate px-1 py-0.5" :title="path">{{ path }}</li>
                                </ul>
                                <div v-else class="flex flex-col gap-2">
                                    <div v-if="treeLoading" class="flex flex-col gap-2 rounded-md border p-3" aria-busy="true">
                                        <Skeleton v-for="i in 4" :key="i" class="h-5 w-full" />
                                    </div>
                                    <Alert v-else-if="treeError" variant="destructive">
                                        <AlertCircle class="size-4" />
                                        <AlertDescription class="flex flex-wrap items-center gap-2">
                                            {{ treeError }}
                                            <Button type="button" variant="outline" size="sm" @click="openTree">
                                                <RotateCw class="size-3.5" aria-hidden="true" />{{ t('restoreSheet.review.retry') }}
                                            </Button>
                                        </AlertDescription>
                                    </Alert>
                                    <SnapshotFileTree v-else v-model="selectedPaths" :entries="treeEntries" :load-children="loadChildren"
                                        compact :label="t('restoreSheet.what.treeLabel')"
                                        class="max-h-72 overflow-y-auto rounded-md border bg-card" />
                                    <p v-if="selectedPaths.length" class="text-xs text-muted-foreground" aria-live="polite">
                                        {{ t('snapshotBrowse.selectedCount', { n: selectedPaths.length }, selectedPaths.length) }}<template
                                            v-if="selectionSummary.files">{{ t('common.listSeparator') }}{{ t('snapshotBrowse.selectedFiles', { n: selectionSummary.files, size: formatBytes(selectionSummary.bytes) }, selectionSummary.files) }}</template><template
                                            v-if="selectionSummary.folders">{{ t('common.listSeparator') }}{{ t('snapshotBrowse.selectedFolders', { n: selectionSummary.folders }, selectionSummary.folders) }}</template>
                                    </p>
                                </div>
                            </template>
                            <FieldError v-if="whatError">{{ whatError }}</FieldError>
                        </FieldSet>
                    </template>

                    <!-- 2. Where -->
                    <template v-else-if="step === 2">
                        <Alert v-if="destinationDeleted">
                            <TriangleAlert class="size-4" />
                            <AlertDescription>
                                {{ t('restoreSheet.deletedWarning', { name: current?.destination_name ?? '' }) }}
                            </AlertDescription>
                        </Alert>

                        <!-- Agent selector: only online agents can receive a restore job -->
                        <Field>
                            <FieldLabel for="agent">{{ t('restoreSheet.targetAgent') }}</FieldLabel>
                            <AsyncCombobox
                                endpoint="/api/v1/agents?status=online"
                                :model-value="agentId ?? ''"
                                :initial-label="agentName || props.presetAgent?.name || current?.agent_name"
                                :placeholder="t('restoreSheet.selectAgent')"
                                :class="agentError ? '[&_button]:border-destructive [&_button]:focus-visible:ring-destructive/30' : ''"
                                @update:model-value="agentId = $event"
                                @update:item="onAgentSelected"
                            />
                            <FieldError v-if="agentError">{{ agentError }}</FieldError>
                        </Field>

                        <FieldSet class="min-w-0 gap-3">
                            <FieldLegend variant="label" class="mb-0">{{ t('restoreSheet.where.restoreTo') }}</FieldLegend>
                            <div class="grid gap-2 sm:grid-cols-2">
                                <ChoiceCard v-model="restoreMode" name="restore-mode" value="custom"
                                    :title="t('restoreSheet.customPath')" :description="t('restoreSheet.where.folderHelp')" />
                                <ChoiceCard v-model="restoreMode" name="restore-mode" value="inplace"
                                    :disabled="inplaceDisabled" :title="t('restoreSheet.originalLocation')"
                                    :description="inplaceDisabled ? t('restoreSheet.windowsUnsupported') : t('restoreSheet.where.originalHelp')" />
                            </div>
                        </FieldSet>

                        <Field v-if="restoreMode === 'custom'">
                            <FieldLabel for="target-path">{{ t('restoreSheet.targetPath') }}</FieldLabel>
                            <Input id="target-path" v-model="targetPath" :placeholder="defaultTargetPath" autocomplete="off"
                                class="font-mono"
                                :class="targetPathError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                            <FieldError v-if="targetPathError">{{ targetPathError }}</FieldError>
                            <FieldDescription v-else>{{ t('restoreSheet.targetPathHelp') }}</FieldDescription>
                        </Field>

                        <Alert v-else variant="destructive">
                            <AlertCircle class="size-4" />
                            <AlertDescription>{{ t('restoreSheet.inplaceWarning') }}</AlertDescription>
                        </Alert>

                        <!-- Credentials of a deleted destination -->
                        <template v-if="destinationDeleted">
                            <Separator />
                            <p class="text-sm font-medium">{{ t('restoreSheet.destinationCredentials') }}</p>

                            <template v-if="destinationType === 's3'">
                                <Field>
                                    <FieldLabel for="restore-access-key">{{ t('restoreSheet.accessKey') }}</FieldLabel>
                                    <Input id="restore-access-key" v-model="accessKey" autocomplete="off"
                                        :class="accessKeyError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                                    <FieldError v-if="accessKeyError">{{ accessKeyError }}</FieldError>
                                </Field>
                                <Field>
                                    <FieldLabel for="restore-secret-key">{{ t('restoreSheet.secretKey') }}</FieldLabel>
                                    <Input id="restore-secret-key" v-model="secretKey" type="password" autocomplete="off"
                                        :class="secretKeyError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                                    <FieldError v-if="secretKeyError">{{ secretKeyError }}</FieldError>
                                </Field>
                            </template>

                            <template v-else-if="destinationType === 'sftp'">
                                <Field>
                                    <FieldLabel for="restore-sftp-password">{{ t('restoreSheet.password') }}</FieldLabel>
                                    <Input id="restore-sftp-password" v-model="credPassword" type="password" autocomplete="off" />
                                </Field>
                                <Field>
                                    <FieldLabel for="restore-sftp-key">{{ t('restoreSheet.privateKey') }}</FieldLabel>
                                    <textarea id="restore-sftp-key" v-model="privateKey" rows="4"
                                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                                        class="border-input-border bg-background placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring flex w-full rounded-md border px-3 py-2 text-sm shadow-xs transition-[color,box-shadow] focus-visible:ring-[3px] resize-none font-mono" />
                                    <FieldDescription>{{ t('restoreSheet.sftpCredHelp') }}</FieldDescription>
                                </Field>
                            </template>

                            <template v-else-if="destinationType === 'rest'">
                                <Field>
                                    <FieldLabel for="restore-rest-user">{{ t('restoreSheet.username') }}</FieldLabel>
                                    <Input id="restore-rest-user" v-model="credUser" autocomplete="off" />
                                </Field>
                                <Field>
                                    <FieldLabel for="restore-rest-password">{{ t('restoreSheet.password') }}</FieldLabel>
                                    <Input id="restore-rest-password" v-model="credPassword" type="password" autocomplete="off" />
                                    <FieldDescription>{{ t('restoreSheet.restCredHelp') }}</FieldDescription>
                                </Field>
                            </template>

                            <p v-else class="text-xs text-muted-foreground">
                                {{ t('restoreSheet.noCredentialsNeeded') }}
                            </p>

                            <Field v-if="repoPasswordRequired">
                                <FieldLabel for="restore-repo-password">{{ t('restoreSheet.repoPassword') }}</FieldLabel>
                                <Input id="restore-repo-password" v-model="repoPassword" type="password" autocomplete="off"
                                    :class="repoPasswordError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                                <FieldError v-if="repoPasswordError">{{ repoPasswordError }}</FieldError>
                                <FieldDescription v-else>{{ t('restoreSheet.repoPasswordHelp') }}</FieldDescription>
                            </Field>
                        </template>
                    </template>

                    <!-- 3. How -->
                    <template v-else-if="step === 3">
                        <FieldSet class="min-w-0 gap-3">
                            <FieldLegend variant="label" class="mb-0">{{ t('restoreSheet.how.existing') }}</FieldLegend>
                            <div class="grid gap-2 sm:grid-cols-2">
                                <ChoiceCard v-for="mode in OVERWRITE_MODES" :key="mode" v-model="overwrite"
                                    name="restore-overwrite" :value="mode"
                                    :title="t(`restoreSheet.how.overwrite.${overwriteKey(mode)}.title`)"
                                    :description="t(`restoreSheet.how.overwrite.${overwriteKey(mode)}.help`)" />
                            </div>
                        </FieldSet>

                        <FieldSet class="min-w-0 gap-4">
                            <FieldLegend variant="label" class="mb-0">{{ t('restoreSheet.how.more') }}</FieldLegend>
                            <Field orientation="horizontal" :data-disabled="!canExactMatch || undefined">
                                <Switch id="restore-exact" v-model="exactMatch" :disabled="!canExactMatch" />
                                <FieldContent>
                                    <FieldLabel for="restore-exact">{{ t('restoreSheet.how.exactMatch') }}</FieldLabel>
                                    <FieldDescription>
                                        {{ canExactMatch ? t('restoreSheet.how.exactMatchHelp') : t('restoreSheet.how.exactMatchNeedsSelection') }}
                                    </FieldDescription>
                                </FieldContent>
                            </Field>
                            <Field orientation="horizontal">
                                <Switch id="restore-verify" v-model="verify" />
                                <FieldContent>
                                    <FieldLabel for="restore-verify">{{ t('restoreSheet.how.verify') }}</FieldLabel>
                                    <FieldDescription>{{ t('restoreSheet.how.verifyHelp') }}</FieldDescription>
                                </FieldContent>
                            </Field>
                        </FieldSet>
                    </template>

                    <!-- 4. Review -->
                    <template v-else>
                        <dl class="divide-y rounded-md border bg-card text-sm">
                            <div v-for="row in [
                                { step: 1, label: t('restoreSheet.steps.what'), value: scope === 'all' ? t('restoreSheet.what.all') : t('restoreSheet.review.paths', { n: selectedPaths.length }, selectedPaths.length) },
                                { step: 2, label: t('restoreSheet.steps.where'), value: t('restoreSheet.review.on', { target: targetLabel, agent: agentName }) },
                                { step: 3, label: t('restoreSheet.steps.how'), value: howLabel },
                            ]" :key="row.step" class="flex items-start gap-3 px-3 py-2.5">
                                <dt class="w-16 shrink-0 text-muted-foreground">{{ row.label }}</dt>
                                <dd class="min-w-0 flex-1 break-words">{{ row.value }}</dd>
                                <Button type="button" variant="link" size="sm" class="h-auto shrink-0 p-0"
                                    :aria-label="t('restoreSheet.review.editStep', { step: row.label })" @click="step = row.step">
                                    {{ t('common.edit') }}
                                </Button>
                            </div>
                        </dl>

                        <section class="flex flex-col gap-3" :aria-busy="previewLoading">
                            <h3 class="text-sm font-medium">{{ t('restoreSheet.review.previewTitle') }}</h3>

                            <div v-if="previewLoading" class="flex flex-col gap-3" role="status">
                                <p class="flex items-center gap-2 text-sm text-muted-foreground">
                                    <Loader2 class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                                    {{ t('restoreSheet.review.previewLoading', { agent: agentName }) }}
                                </p>
                                <Skeleton class="h-2.5 w-full rounded-full" />
                                <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
                                    <Skeleton v-for="i in 4" :key="i" class="h-16" />
                                </div>
                            </div>

                            <Alert v-else-if="previewError" variant="destructive">
                                <AlertCircle class="size-4" />
                                <AlertTitle>{{ t('restoreSheet.review.previewFailed') }}</AlertTitle>
                                <AlertDescription class="flex flex-col items-start gap-2">
                                    <span>{{ previewError }}</span>
                                    <span>{{ t('restoreSheet.review.previewSkip') }}</span>
                                    <Button type="button" variant="outline" size="sm" @click="runPreview">
                                        <RotateCw class="size-3.5" aria-hidden="true" />{{ t('restoreSheet.review.retry') }}
                                    </Button>
                                </AlertDescription>
                            </Alert>

                            <RestorePreviewSummary v-else-if="preview && previewReady" :preview="preview" />
                        </section>

                        <div v-if="needsConfirm && !previewLoading" class="flex flex-col gap-2 rounded-md border border-status-failing/40 bg-status-failing-soft p-3">
                            <p class="text-sm font-medium text-status-failing">{{ t('restoreSheet.review.confirmTitle') }}</p>
                            <p class="text-sm text-status-failing">
                                {{ deletes === null ? t('restoreSheet.review.confirmBodyUnknown') : t('restoreSheet.review.confirmBody', { n: formatCount(deletes) }, deletes) }}
                            </p>
                            <Field>
                                <FieldLabel for="restore-confirm" class="text-status-failing">
                                    {{ t('restoreSheet.review.confirmLabel', { word: confirmWord }) }}
                                </FieldLabel>
                                <Input id="restore-confirm" v-model="confirmText" autocomplete="off" spellcheck="false" class="bg-background" />
                            </Field>
                        </div>

                        <Alert v-if="startError" variant="destructive">
                            <AlertCircle class="size-4" />
                            <AlertDescription>{{ startError }}</AlertDescription>
                        </Alert>
                    </template>
                </FieldGroup>

                <!-- Enter in a field moves on, as the primary button does -->
                <button type="submit" class="hidden" tabindex="-1" aria-hidden="true" />
            </form>

            <SheetFooter class="flex-row items-center justify-between gap-2 border-t px-4 py-3 sm:justify-between">
                <template v-if="phase === 'running'">
                    <Button type="button" variant="outline" @click="openJob">{{ t('restoreSheet.openJob') }}</Button>
                    <Button type="button" @click="onOpenChange(false)">{{ t('common.close') }}</Button>
                </template>
                <template v-else>
                    <Button v-if="step > 1" type="button" variant="ghost" :disabled="starting" @click="back">
                        <ChevronLeft class="size-4" aria-hidden="true" />{{ t('restoreSheet.back') }}
                    </Button>
                    <Button v-else type="button" variant="ghost" @click="onOpenChange(false)">{{ t('restoreSheet.cancel') }}</Button>
                    <Button type="button" data-testid="restore-next"
                        :variant="step === REVIEW && exactMatch ? 'destructive' : 'default'"
                        :disabled="step === REVIEW && !canStart" @click="next">
                        <Loader2 v-if="starting" class="size-4 motion-safe:animate-spin" aria-hidden="true" />
                        {{ primaryLabel }}
                        <ChevronRight v-if="step < REVIEW" class="size-4" aria-hidden="true" />
                    </Button>
                </template>
            </SheetFooter>
        </SheetContent>
    </Sheet>
</template>
