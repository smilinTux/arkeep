<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useForm, useField } from 'vee-validate'
import { toTypedSchema } from '@vee-validate/zod'
import { z } from 'zod'
import { FieldError } from '@/components/ui/field'
import { integerInRange } from '@/lib/validation'
import { formatDateTime } from '@/lib/format'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Download, KeyRound, Loader2, Play, RefreshCw } from '@lucide/vue'
import { api, apiErrorMessage } from '@/services/api'
import UnsavedChangesBar from '@/components/shared/UnsavedChangesBar.vue'
import type { ApiResponse, Destination, PaginatedResponse, RecoveryKitStatus, SelfBackupStatus } from '@/types'

// Mirror the server: selfbackup.MinKeepLast/MaxKeepLast and
// recoverykit.MinPassphraseLength/MinPassphraseDistinct.
const MAX_KEEP_LAST = 365
// selfbackup.MinStreamTimeoutMinutes/MaxStreamTimeoutMinutes/DefaultStreamTimeoutMinutes.
const MIN_STREAM_TIMEOUT = 10
const MAX_STREAM_TIMEOUT = 1440
const DEFAULT_STREAM_TIMEOUT = 240
const MIN_PASSPHRASE_LENGTH = 16
const MIN_PASSPHRASE_DISTINCT = 8

const { t } = useI18n()

const loading = ref(false)
const status = ref<SelfBackupStatus | null>(null)
const destinations = ref<Destination[]>([])
const submitError = ref<string | null>(null)
const success = ref(false)
const running = ref(false)
const runMessage = ref<string | null>(null)
const runError = ref<string | null>(null)

// ---------------------------------------------------------------------------
// Self-backup settings
// ---------------------------------------------------------------------------

const { handleSubmit, resetForm, isSubmitting, meta } = useForm({
    validationSchema: toTypedSchema(z.object({
        enabled: z.boolean(),
        destination_id: z.string().nullable(),
        schedule: z.string().trim(),
        keep_last: integerInRange(1, MAX_KEEP_LAST),
        stream_timeout_minutes: integerInRange(MIN_STREAM_TIMEOUT, MAX_STREAM_TIMEOUT),
    }).superRefine((v, ctx) => {
        if (!v.enabled) return
        if (!v.destination_id) {
            ctx.addIssue({ code: 'custom', path: ['destination_id'], message: t('settingsServerBackup.destinationRequired') })
        }
        if (!v.schedule) {
            ctx.addIssue({ code: 'custom', path: ['schedule'], message: t('settingsServerBackup.scheduleRequired') })
        }
    })),
    initialValues: { enabled: false, destination_id: null as string | null, schedule: '', keep_last: 14, stream_timeout_minutes: DEFAULT_STREAM_TIMEOUT },
})

const { value: enabled } = useField<boolean>('enabled')
const { value: destinationId, errorMessage: destinationError } = useField<string | null>('destination_id')
const { value: schedule, errorMessage: scheduleError } = useField<string>('schedule')
const { value: keepLast, errorMessage: keepLastError } = useField<number | string>('keep_last')
const { value: streamTimeout, errorMessage: streamTimeoutError } = useField<number | string>('stream_timeout_minutes')

function applyStatus(st: SelfBackupStatus) {
    status.value = st
    resetForm({
        values: {
            enabled: st.enabled,
            destination_id: st.destination_id,
            schedule: st.schedule,
            keep_last: st.keep_last,
            stream_timeout_minutes: st.stream_timeout_minutes || DEFAULT_STREAM_TIMEOUT,
        },
    })
}

async function fetchDestinations() {
    const all: Destination[] = []
    for (let offset = 0; ; offset += 100) {
        const res = await api<ApiResponse<PaginatedResponse<Destination>>>(`/api/v1/destinations?limit=100&offset=${offset}`)
        all.push(...res.data.items)
        if (res.data.items.length < 100 || all.length >= res.data.total) break
    }
    destinations.value = all
}

async function fetchAll() {
    loading.value = true
    try {
        const [st] = await Promise.all([
            api<ApiResponse<SelfBackupStatus>>('/api/v1/settings/self-backup'),
            fetchDestinations(),
            fetchKitStatus(),
        ])
        applyStatus(st.data)
    } finally {
        loading.value = false
    }
}

onMounted(fetchAll)

const submit = handleSubmit(async (values) => {
    submitError.value = null
    success.value = false
    try {
        const res = await api<ApiResponse<SelfBackupStatus>>('/api/v1/settings/self-backup', {
            method: 'PUT',
            body: {
                enabled: values.enabled,
                destination_id: values.destination_id,
                schedule: values.schedule,
                keep_last: values.keep_last,
                stream_timeout_minutes: values.stream_timeout_minutes,
            },
        })
        applyStatus(res.data)
        await fetchKitStatus()
        success.value = true
        setTimeout(() => { success.value = false }, 3000)
    } catch (e: any) {
        submitError.value = apiErrorMessage(e, t('settingsServerBackup.saveFailed'))
    }
})

function discard() {
    submitError.value = null
    resetForm()
}

async function runNow() {
    running.value = true
    runError.value = null
    runMessage.value = null
    try {
        await api('/api/v1/settings/self-backup/run', { method: 'POST' })
        runMessage.value = t('settingsServerBackup.runStarted')
        setTimeout(() => { runMessage.value = null }, 6000)
    } catch (e: any) {
        runError.value = apiErrorMessage(e, t('settingsServerBackup.runFailed'))
    } finally {
        running.value = false
    }
}

const lastStatusLabel = computed(() => {
    switch (status.value?.last_status) {
        case 'succeeded': return t('settingsServerBackup.statusSucceeded')
        case 'failed': return t('settingsServerBackup.statusFailed')
        case 'cancelled': return t('settingsServerBackup.statusCancelled')
        case 'interrupted': return t('settingsServerBackup.statusInterrupted')
        default: return t('settingsServerBackup.never')
    }
})

const rotating = ref(false)
const rotateMessage = ref<string | null>(null)
const rotateError = ref<string | null>(null)

async function rotateKey() {
    if (!window.confirm(t('settingsServerBackup.archiveKey.rotateConfirm'))) return
    rotating.value = true
    rotateMessage.value = null
    rotateError.value = null
    try {
        await api('/api/v1/settings/self-backup/rotate-key', { method: 'POST' })
        rotateMessage.value = t('settingsServerBackup.archiveKey.rotated')
        await Promise.all([fetchAll(), fetchKitStatus()])
    } catch (e: any) {
        rotateError.value = apiErrorMessage(e, t('settingsServerBackup.archiveKey.rotateFailed'))
    } finally {
        rotating.value = false
    }
}

const retiring = ref<string | null>(null)
const retireMessage = ref<string | null>(null)
const retireError = ref<string | null>(null)

// retireKey removes an older archive key. The server refuses while any
// repository still holds a snapshot encrypted to it, and says what to forget.
async function retireKey(fingerprint: string, force = false) {
    const question = force
        ? t('settingsServerBackup.archiveKey.retireForceConfirm')
        : t('settingsServerBackup.archiveKey.retireConfirm', { fingerprint })
    if (!window.confirm(question)) return
    retiring.value = fingerprint
    retireMessage.value = null
    retireError.value = null
    try {
        await api('/api/v1/settings/self-backup/retire-key', { method: 'POST', body: { fingerprint, force } })
        retireMessage.value = t('settingsServerBackup.archiveKey.retired')
        await fetchAll()
    } catch (e: any) {
        retireError.value = apiErrorMessage(e, t('settingsServerBackup.archiveKey.retireFailed'))
    } finally {
        retiring.value = null
    }
}

const retireNeedsForce = computed(() => retireError.value?.includes('with force') ?? false)
const lastRetired = ref<string | null>(null)

function when(iso: string | null | undefined): string {
    return iso ? formatDateTime(iso) : t('settingsServerBackup.never')
}

// ---------------------------------------------------------------------------
// Recovery kit
// ---------------------------------------------------------------------------

const kit = ref<RecoveryKitStatus | null>(null)
const currentPassword = ref('')
const totpCode = ref('')
const passphrase = ref('')
const passphraseConfirm = ref('')
const exporting = ref(false)
const kitError = ref<string | null>(null)
const kitDownloaded = ref<string | null>(null)

async function fetchKitStatus() {
    const res = await api<ApiResponse<RecoveryKitStatus>>('/api/v1/settings/recovery-kit')
    kit.value = res.data
}

// passphraseProblem mirrors recoverykit.ValidatePassphrase, so the button
// stays disabled until the server would accept it.
const passphraseProblem = computed<string | null>(() => {
    const p = passphrase.value
    if (p === '') return null
    if ([...p].length < MIN_PASSPHRASE_LENGTH) {
        return t('settingsServerBackup.kit.passphraseTooShort', { min: MIN_PASSPHRASE_LENGTH })
    }
    if (new Set([...p]).size < MIN_PASSPHRASE_DISTINCT) {
        return t('settingsServerBackup.kit.passphraseTooRepetitive', { min: MIN_PASSPHRASE_DISTINCT })
    }
    if (p.trim() !== p) return t('settingsServerBackup.kit.passphraseSpaces')
    return null
})
const confirmProblem = computed(() =>
    passphraseConfirm.value !== '' && passphraseConfirm.value !== passphrase.value
        ? t('settingsServerBackup.kit.passphraseMismatch')
        : null)
const canExport = computed(() =>
    currentPassword.value !== '' && passphrase.value !== '' && !passphraseProblem.value &&
    (!kit.value?.second_factor_required || /^[0-9]{6}$/.test(totpCode.value)) &&
    !kit.value?.export_blocked_until &&
    passphraseConfirm.value === passphrase.value && !exporting.value)

function saveFile(name: string, content: string) {
    const url = URL.createObjectURL(new Blob([content], { type: 'text/plain' }))
    const a = document.createElement('a')
    a.href = url
    a.download = name
    document.body.appendChild(a)
    a.click()
    a.remove()
    // Some browsers start the download after click() returns: revoking the
    // URL at once can cancel it.
    setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

async function exportKit() {
    if (!canExport.value) return
    exporting.value = true
    kitError.value = null
    kitDownloaded.value = null
    try {
        const file = await api<string>('/api/v1/settings/recovery-kit', {
            method: 'POST',
            body: {
                current_password: currentPassword.value,
                totp_code: kit.value?.second_factor_required ? totpCode.value : undefined,
                passphrase: passphrase.value,
            },
            responseType: 'text',
        } as never)
        const name = `arkeep-recovery-kit-${new Date().toISOString().slice(0, 10)}.txt`
        saveFile(name, file)
        kitDownloaded.value = name
        await fetchKitStatus()
    } catch (e: any) {
        // A text response type leaves the error body unparsed.
        if (typeof e?.data === 'string') {
            try { e.data = JSON.parse(e.data) } catch { /* keep the fallback */ }
        }
        kitError.value = apiErrorMessage(e, t('settingsServerBackup.kit.exportFailed'))
        // The account's two-factor state may have changed since the page
        // loaded (turned on or off elsewhere): reload what the form asks for.
        const code = e?.data?.code ?? e?.data?.error?.code
        if (code === 'second_factor_required' || code === 'two_factor_recently_disabled') {
            await fetchKitStatus().catch(() => undefined)
        }
    } finally {
        // Nothing typed here outlives the attempt.
        currentPassword.value = ''
        totpCode.value = ''
        passphrase.value = ''
        passphraseConfirm.value = ''
        exporting.value = false
    }
}
</script>

<template>
    <div class="flex items-start justify-between gap-4 mb-6">
        <div>
            <h2 class="text-base font-semibold">{{ t('settingsServerBackup.title') }}</h2>
            <p class="mt-1 text-sm text-muted-foreground">{{ t('settingsServerBackup.description') }}</p>
        </div>
        <Button variant="outline" size="icon" :aria-label="t('common.refresh')" :disabled="loading" @click="fetchAll">
            <RefreshCw class="size-4" :class="{ 'animate-spin': loading }" />
        </Button>
    </div>

    <template v-if="loading && !status">
        <div class="flex flex-col gap-4">
            <Skeleton class="h-24 w-full rounded-lg" />
            <Skeleton class="h-16 w-full rounded-lg" />
            <Skeleton class="h-16 w-full rounded-lg" />
        </div>
    </template>

    <div v-else-if="status" class="flex flex-col gap-6">
        <Alert v-if="!status.supported" variant="destructive" data-testid="unsupported">
            <AlertDescription>{{ t('settingsServerBackup.unsupported', { reason: status.unsupported_reason ?? '' }) }}</AlertDescription>
        </Alert>

        <!-- ── Status ─────────────────────────────────────────────────── -->
        <div class="flex flex-col gap-3 rounded-lg border px-4 py-3" data-testid="self-backup-status">
            <div class="flex items-center justify-between gap-4">
                <div class="flex items-center gap-2">
                    <p class="text-sm font-medium">{{ t('settingsServerBackup.statusTitle') }}</p>
                    <Badge v-if="status.overdue" variant="destructive">{{ t('settingsServerBackup.overdue') }}</Badge>
                    <Badge v-else-if="status.failing" variant="destructive">{{ t('settingsServerBackup.statusFailed') }}</Badge>
                </div>
                <Button type="button" variant="outline" size="sm"
                    :disabled="running || !status.enabled || !status.supported || meta.dirty" @click="runNow">
                    <Loader2 v-if="running" class="size-4 animate-spin" />
                    <Play v-else class="size-4" />
                    {{ t('settingsServerBackup.runNow') }}
                </Button>
            </div>
            <dl class="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
                <dt class="text-muted-foreground">{{ t('settingsServerBackup.lastRun') }}</dt>
                <dd>{{ when(status.last_run_at) }} <span v-if="status.last_run_at">({{ lastStatusLabel }})</span></dd>
                <dt class="text-muted-foreground">{{ t('settingsServerBackup.lastSuccess') }}</dt>
                <dd>{{ when(status.last_success_at) }}</dd>
                <dt class="text-muted-foreground">{{ t('settingsServerBackup.nextRun') }}</dt>
                <dd>{{ status.enabled ? when(status.next_run_at) : t('settingsServerBackup.disabled') }}</dd>
                <template v-if="status.agent_name">
                    <dt class="text-muted-foreground">{{ t('settingsServerBackup.agent') }}</dt>
                    <dd>{{ status.agent_name }}</dd>
                </template>
            </dl>
            <p v-if="status.failing && status.last_error" class="text-xs text-destructive">{{ status.last_error }}</p>
            <p v-if="status.enabled && status.agent_problem" class="text-xs text-destructive">{{ status.agent_problem }}</p>
            <p v-if="runMessage" class="text-xs text-emerald-600 dark:text-emerald-400">{{ runMessage }}</p>
            <p v-if="runError" class="text-xs text-destructive">{{ runError }}</p>
        </div>

        <!-- ── Settings ───────────────────────────────────────────────── -->
        <form novalidate class="flex flex-col gap-4" @submit="submit">
            <Alert v-if="success" class="border-emerald-500/30 bg-emerald-500/5 text-emerald-600 dark:text-emerald-400">
                <AlertDescription>{{ t('settingsServerBackup.saved') }}</AlertDescription>
            </Alert>

            <div class="flex items-center justify-between rounded-lg border px-4 py-3">
                <div>
                    <Label for="self-backup-enabled" class="text-sm font-medium">{{ t('settingsServerBackup.enabledLabel') }}</Label>
                    <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.enabledHelp') }}</p>
                </div>
                <Switch id="self-backup-enabled" :model-value="enabled" @update:model-value="enabled = $event" />
            </div>

            <div class="flex flex-col gap-2 rounded-lg border px-4 py-3">
                <Label for="self-backup-destination" class="text-sm font-medium">{{ t('settingsServerBackup.destinationLabel') }}</Label>
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.destinationHelp') }}</p>
                <Select :model-value="destinationId ?? undefined" @update:model-value="destinationId = ($event as string) || null">
                    <SelectTrigger id="self-backup-destination" class="max-w-80">
                        <SelectValue :placeholder="t('settingsServerBackup.destinationPlaceholder')" />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem v-for="d in destinations" :key="d.id" :value="d.id">{{ d.name }}</SelectItem>
                    </SelectContent>
                </Select>
                <FieldError v-if="destinationError">{{ destinationError }}</FieldError>
            </div>

            <div class="flex flex-col gap-2 rounded-lg border px-4 py-3">
                <Label for="self-backup-schedule" class="text-sm font-medium">{{ t('settingsServerBackup.scheduleLabel') }}</Label>
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.scheduleHelp') }}</p>
                <Input id="self-backup-schedule" v-model="schedule" class="max-w-60 font-mono"
                    :class="scheduleError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="scheduleError">{{ scheduleError }}</FieldError>
            </div>

            <div class="flex flex-col gap-2 rounded-lg border px-4 py-3">
                <Label for="self-backup-keep-last" class="text-sm font-medium">{{ t('settingsServerBackup.keepLastLabel') }}</Label>
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.keepLastHelp') }}</p>
                <Input id="self-backup-keep-last" v-model="keepLast" type="number" min="1" :max="MAX_KEEP_LAST" class="max-w-40"
                    :class="keepLastError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="keepLastError">{{ keepLastError }}</FieldError>
            </div>

            <div class="flex flex-col gap-2 rounded-lg border px-4 py-3">
                <Label for="self-backup-stream-timeout" class="text-sm font-medium">{{ t('settingsServerBackup.streamTimeoutLabel') }}</Label>
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.streamTimeoutHelp', { default: DEFAULT_STREAM_TIMEOUT }) }}</p>
                <Input id="self-backup-stream-timeout" v-model="streamTimeout" type="number" :min="MIN_STREAM_TIMEOUT" :max="MAX_STREAM_TIMEOUT" class="max-w-40"
                    :class="streamTimeoutError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="streamTimeoutError">{{ streamTimeoutError }}</FieldError>
            </div>
        </form>

        <!-- ── Archive key ────────────────────────────────────────────── -->
        <div class="flex flex-col gap-2 rounded-lg border px-4 py-3" data-testid="archive-key">
            <div class="flex items-start justify-between gap-4">
                <div>
                    <h3 class="text-sm font-medium">{{ t('settingsServerBackup.archiveKey.title') }}</h3>
                    <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.archiveKey.help') }}</p>
                </div>
                <Button v-if="status.archive_keys > 0" variant="outline" size="sm"
                    :disabled="rotating || status.archive_keys >= status.max_archive_keys" data-testid="rotate-key" @click="rotateKey">
                    <Loader2 v-if="rotating" class="size-4 animate-spin" />
                    <KeyRound v-else class="size-4" />
                    {{ t('settingsServerBackup.archiveKey.rotate') }}
                </Button>
            </div>
            <template v-if="status.archive_keys > 0">
                <code class="break-all text-xs" data-testid="archive-public-key">{{ status.archive_public_key }}</code>
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.archiveKey.count', { count: status.archive_keys }, status.archive_keys) }}</p>
                <p v-if="status.archive_keys >= status.max_archive_keys" class="text-xs text-amber-600 dark:text-amber-400" data-testid="key-cap">
                    {{ t('settingsServerBackup.archiveKey.atCap', { max: status.max_archive_keys }) }}
                </p>
                <ul v-if="(status.keys?.length ?? 0) > 1" class="flex flex-col gap-1" data-testid="archive-keys">
                    <li v-for="k in status.keys" :key="k.fingerprint" class="flex items-center justify-between gap-3 text-xs">
                        <span>
                            <code>{{ k.fingerprint }}</code>
                            <span class="text-muted-foreground"> {{ formatDateTime(k.created_at) }}</span>
                            <Badge v-if="k.current" variant="secondary" class="ml-2">{{ t('settingsServerBackup.archiveKey.current') }}</Badge>
                        </span>
                        <Button v-if="!k.current" variant="ghost" size="sm" :disabled="retiring !== null"
                            :data-testid="`retire-${k.fingerprint}`" @click="lastRetired = k.fingerprint; retireKey(k.fingerprint)">
                            <Loader2 v-if="retiring === k.fingerprint" class="size-4 animate-spin" />
                            {{ t('settingsServerBackup.archiveKey.retire') }}
                        </Button>
                    </li>
                </ul>
                <p v-if="(status.keys?.length ?? 0) > 1" class="text-xs text-muted-foreground">{{ t('settingsServerBackup.archiveKey.retireHelp') }}</p>
            </template>
            <p v-else class="text-xs text-muted-foreground">{{ t('settingsServerBackup.archiveKey.none') }}</p>
            <p v-if="rotateMessage" class="text-xs text-emerald-600 dark:text-emerald-400">{{ rotateMessage }}</p>
            <p v-if="rotateError" class="text-xs text-destructive">{{ rotateError }}</p>
            <p v-if="retireMessage" class="text-xs text-emerald-600 dark:text-emerald-400">{{ retireMessage }}</p>
            <p v-if="retireError" class="text-xs text-destructive" data-testid="retire-error">{{ retireError }}</p>
            <div v-if="retireNeedsForce && lastRetired">
                <Button variant="outline" size="sm" data-testid="retire-force" @click="retireKey(lastRetired, true)">
                    {{ t('settingsServerBackup.archiveKey.retireForce') }}
                </Button>
            </div>
        </div>

        <Separator />

        <!-- ── Recovery kit ───────────────────────────────────────────── -->
        <div class="flex flex-col gap-4" data-testid="recovery-kit">
            <div>
                <h3 class="text-sm font-semibold">{{ t('settingsServerBackup.kit.title') }}</h3>
                <p class="mt-1 text-sm text-muted-foreground">{{ t('settingsServerBackup.kit.description') }}</p>
            </div>

            <p v-if="kit && !kit.generated" class="text-sm text-amber-600 dark:text-amber-400" data-testid="kit-never">
                {{ t('settingsServerBackup.kit.never') }}
            </p>
            <p v-else-if="kit" class="text-sm" data-testid="kit-generated">
                {{ t('settingsServerBackup.kit.generated', { when: formatDateTime(kit.generated_at), by: kit.generated_by ?? '' }) }}
            </p>
            <Alert v-if="kit?.export_blocked_until" variant="destructive" data-testid="kit-blocked">
                <AlertDescription>{{ t('settingsServerBackup.kit.blocked', { when: formatDateTime(kit.export_blocked_until) }) }}</AlertDescription>
            </Alert>
            <Alert v-if="kit?.stale" variant="destructive" data-testid="kit-stale">
                <AlertDescription>{{ t('settingsServerBackup.kit.stale') }}</AlertDescription>
            </Alert>

            <Alert v-if="kitDownloaded" class="border-emerald-500/30 bg-emerald-500/5 text-emerald-600 dark:text-emerald-400">
                <AlertDescription>{{ t('settingsServerBackup.kit.downloaded', { name: kitDownloaded }) }}</AlertDescription>
            </Alert>

            <form novalidate class="flex flex-col gap-3 rounded-lg border px-4 py-3" @submit.prevent="exportKit">
                <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.kit.warning') }}</p>
                <div class="flex flex-col gap-2">
                    <Label for="kit-current-password">{{ t('settingsServerBackup.kit.currentPassword') }}</Label>
                    <Input id="kit-current-password" v-model="currentPassword" type="password" autocomplete="current-password" class="max-w-80" />
                </div>
                <div v-if="kit?.second_factor_required" class="flex flex-col gap-2">
                    <Label for="kit-totp">{{ t('settingsServerBackup.kit.totpCode') }}</Label>
                    <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.kit.totpHelp') }}</p>
                    <Input id="kit-totp" v-model="totpCode" inputmode="numeric" autocomplete="one-time-code" maxlength="6" class="max-w-40 font-mono" />
                </div>
                <div class="flex flex-col gap-2">
                    <Label for="kit-passphrase">{{ t('settingsServerBackup.kit.passphrase') }}</Label>
                    <p class="text-xs text-muted-foreground">{{ t('settingsServerBackup.kit.passphraseHelp', { min: MIN_PASSPHRASE_LENGTH }) }}</p>
                    <Input id="kit-passphrase" v-model="passphrase" type="password" autocomplete="new-password" class="max-w-80" />
                    <FieldError v-if="passphraseProblem">{{ passphraseProblem }}</FieldError>
                </div>
                <div class="flex flex-col gap-2">
                    <Label for="kit-passphrase-confirm">{{ t('settingsServerBackup.kit.passphraseConfirm') }}</Label>
                    <Input id="kit-passphrase-confirm" v-model="passphraseConfirm" type="password" autocomplete="new-password" class="max-w-80" />
                    <FieldError v-if="confirmProblem">{{ confirmProblem }}</FieldError>
                </div>
                <p v-if="kitError" class="text-sm text-destructive" data-testid="kit-error">{{ kitError }}</p>
                <div>
                    <Button type="submit" :disabled="!canExport">
                        <Loader2 v-if="exporting" class="size-4 animate-spin" />
                        <Download v-else class="size-4" />
                        {{ t('settingsServerBackup.kit.export') }}
                    </Button>
                </div>
            </form>
        </div>
    </div>

    <UnsavedChangesBar v-if="status" :dirty="meta.dirty" :saving="isSubmitting" :error="submitError"
        @save="submit" @discard="discard" />
</template>
