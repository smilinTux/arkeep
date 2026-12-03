<script setup lang="ts">
// "Test destination": an agent tries what the destination's credentials can
// do (list, read the repository config, write and delete a small object under
// .arkeep-probe/, and on S3 the bucket's versioning and Object Lock) and the
// server keeps the latest result of each credential role. It answers "will
// backups work from there, and can this key delete them?" before the first
// backup does.
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { AsyncCombobox } from '@/components/ui/async-combobox'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { AlertTriangle, FlaskConical, Loader2 } from '@lucide/vue'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Destination, ProbeDestinationRequest, ProbeDestinationResponse } from '@/types'
import { formatBytes, formatDate } from '@/lib/format'
import { isStale, orderedRoles, probeRows, probeStatusClass, probeWarnings } from '@/lib/destinationProbe'

const { t } = useI18n()

// has_maintenance_credentials comes from the destination maintenance
// credentials feature (ADR 0030). Where the API does not send it, there is
// one set of credentials and no role to choose.
const props = defineProps<{ destination: Destination & { has_maintenance_credentials?: boolean } }>()
const emit = defineEmits<{ changed: [] }>()

// The agent that runs the test: the maintenance agent by default, since it
// is the one agent known to reach the destination.
const agentId = ref(props.destination.retention_agent_id || '')
// The credentials to test: those backups use, or those retention sweeps,
// checks and repairs use. The maintenance role can only be chosen when the
// destination has its own maintenance credentials; without them every job
// uses the backup credentials, so testing those covers both.
const role = ref<'backup' | 'maintenance'>('backup')
const showRolePicker = computed(() => props.destination.has_maintenance_credentials !== undefined)
const maintenanceAvailable = computed(() => props.destination.has_maintenance_credentials === true)
const running = ref(false)
const error = ref<string | null>(null)

// The probe this section ran last, shown until the destination reloads with it.
const latest = ref<ProbeDestinationResponse | null>(null)

const records = computed(() => {
    const all = { ...(props.destination.probe_results ?? {}) }
    if (latest.value) {
        const { role, ...record } = latest.value
        all[role] = record
    }
    return all
})
const roles = computed(() => orderedRoles(records.value))

async function runProbe() {
    if (!agentId.value) return
    running.value = true
    error.value = null
    try {
        const body: ProbeDestinationRequest = {
            agent_id: agentId.value,
            role: maintenanceAvailable.value ? role.value : 'backup',
        }
        const res = await api<ApiResponse<ProbeDestinationResponse>>(`/api/v1/destinations/${props.destination.id}/probe`, {
            method: 'POST',
            body,
        })
        latest.value = res.data
        emit('changed')
    } catch (e: unknown) {
        error.value = apiErrorMessage(e, t('destinationProbe.failed'))
    } finally {
        running.value = false
    }
}
</script>

<template>
    <div class="flex flex-col gap-4 rounded-xl border bg-card px-4 py-4 text-card-foreground shadow-xs sm:px-5" data-testid="probe-section">
        <div class="flex flex-col gap-1">
            <h2 class="text-base font-semibold">{{ t('destinationProbe.title') }}</h2>
            <p class="text-sm text-muted-foreground">{{ t('destinationProbe.help') }}</p>
        </div>

        <div class="flex items-end gap-2 flex-wrap">
            <Field class="w-64">
                <FieldLabel for="probe-agent">{{ t('destinationProbe.agent') }}</FieldLabel>
                <AsyncCombobox
                    endpoint="/api/v1/agents"
                    :model-value="agentId"
                    :initial-label="destination.retention_agent_name"
                    :placeholder="t('destinationProbe.selectAgent')"
                    @update:model-value="agentId = $event"
                />
            </Field>
            <Field v-if="showRolePicker" class="w-56">
                <FieldLabel for="probe-role">{{ t('destinationProbe.credentialsRole') }}</FieldLabel>
                <NativeSelect id="probe-role" v-model="role" class="w-full" data-testid="probe-role">
                    <NativeSelectOption value="backup">{{ t('destinationProbe.roleBackup') }}</NativeSelectOption>
                    <NativeSelectOption value="maintenance" :disabled="!maintenanceAvailable">{{ t('destinationProbe.roleMaintenance') }}</NativeSelectOption>
                </NativeSelect>
            </Field>
            <Button size="sm" variant="outline" data-testid="probe-run" :disabled="!agentId || running" @click="runProbe">
                <Loader2 v-if="running" class="w-4 h-4 mr-1.5 animate-spin" />
                <FlaskConical v-else class="w-4 h-4 mr-1.5" />
                {{ running ? t('destinationProbe.running') : t('destinationProbe.run') }}
            </Button>
        </div>

        <FieldDescription v-if="showRolePicker && !maintenanceAvailable" data-testid="probe-role-hint">
            {{ t('destinationProbe.noMaintenanceCredentials') }}
        </FieldDescription>

        <Alert v-if="error" variant="destructive" data-testid="probe-error">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <p v-if="roles.length === 0 && !error" class="text-sm text-muted-foreground" data-testid="probe-never">
            {{ t('destinationProbe.never') }}
        </p>

        <div v-for="r in roles" :key="r" class="flex flex-col gap-3 border-t pt-4" :data-testid="`probe-result-${r}`">
            <div class="flex items-center gap-2 flex-wrap text-sm">
                <span class="font-medium">{{ r === 'maintenance' ? t('destinationProbe.roleMaintenance') : t('destinationProbe.roleBackup') }}</span>
                <span class="text-xs text-muted-foreground">
                    {{ t('destinationProbe.testedFrom', { agent: records[r]!.agent_name || records[r]!.agent_id, when: formatDate(records[r]!.probed_at) }) }}
                </span>
                <Badge v-if="isStale(records[r]!)" variant="outline" data-testid="probe-stale">
                    {{ t('destinationProbe.stale') }}
                </Badge>
            </div>

            <div class="grid gap-x-6 gap-y-2 sm:grid-cols-2">
                <div v-for="row in probeRows(records[r]!.result)" :key="row.key" class="flex flex-col gap-0.5">
                    <div class="flex items-center gap-2">
                        <span class="text-sm w-40 shrink-0">{{ t(`destinationProbe.checks.${row.key}`) }}</span>
                        <Badge variant="outline" :class="probeStatusClass(row.check.status)" :data-testid="`probe-${r}-${row.key}`">
                            {{ t(`destinationProbe.status.${row.check.status}`) }}
                        </Badge>
                    </div>
                    <p v-if="row.check.detail" class="text-xs text-muted-foreground break-words">{{ row.check.detail }}</p>
                </div>
            </div>

            <dl class="grid gap-x-6 gap-y-1 sm:grid-cols-2 text-sm">
                <template v-if="records[r]!.result.versioning">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.versioning') }}</dt>
                    <dd data-testid="probe-versioning">{{ t(`destinationProbe.versioningState.${records[r]!.result.versioning}`) }}</dd>
                </template>
                <template v-if="records[r]!.result.backend === 's3'">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.objectLock') }}</dt>
                    <dd data-testid="probe-object-lock">
                        {{ records[r]!.result.retention_mode
                            ? t('destinationProbe.retention', { mode: records[r]!.result.retention_mode, until: formatDate(records[r]!.result.retain_until) })
                            : t('destinationProbe.noRetention') }}
                    </dd>
                </template>
                <template v-if="records[r]!.result.free_bytes !== undefined">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.freeSpace') }}</dt>
                    <dd>
                        {{ records[r]!.result.total_bytes
                            ? t('destinationProbe.freeOfTotal', { free: formatBytes(records[r]!.result.free_bytes ?? 0), total: formatBytes(records[r]!.result.total_bytes ?? 0) })
                            : formatBytes(records[r]!.result.free_bytes ?? 0) }}
                    </dd>
                </template>
            </dl>

            <Alert v-for="w in probeWarnings(records[r]!.result, destination)" :key="w.key" :data-testid="`probe-warning-${w.key}`">
                <AlertTriangle class="w-4 h-4" />
                <AlertDescription class="text-sm">{{ t(`destinationProbe.warnings.${w.key}`, w.params ?? {}) }}</AlertDescription>
            </Alert>
        </div>
    </div>
</template>
