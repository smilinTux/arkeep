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
import { Field, FieldLabel } from '@/components/ui/field'
import { AlertTriangle, FlaskConical, Loader2 } from '@lucide/vue'
import { api, apiErrorMessage } from '@/services/api'
import type { ApiResponse, Destination, ProbeDestinationRequest, ProbeDestinationResponse } from '@/types'
import { formatBytes, formatDate } from '@/lib/format'
import { isStale, orderedRoles, probeRows, probeStatusClass, probeWarnings } from '@/lib/destinationProbe'

const { t } = useI18n()

const props = defineProps<{ destination: Destination }>()
const emit = defineEmits<{ changed: [] }>()

// The agent that runs the test: the maintenance agent by default, since it
// is the one agent known to reach the destination.
const agentId = ref(props.destination.retention_agent_id || '')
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
        // Every job uses the destination's one set of credentials, so the
        // backup role covers maintenance too.
        const body: ProbeDestinationRequest = { agent_id: agentId.value, role: 'backup' }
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
            <Button size="sm" variant="outline" data-testid="probe-run" :disabled="!agentId || running" @click="runProbe">
                <Loader2 v-if="running" class="w-4 h-4 mr-1.5 animate-spin" />
                <FlaskConical v-else class="w-4 h-4 mr-1.5" />
                {{ running ? t('destinationProbe.running') : t('destinationProbe.run') }}
            </Button>
        </div>

        <Alert v-if="error" variant="destructive" data-testid="probe-error">
            <AlertDescription>{{ error }}</AlertDescription>
        </Alert>

        <p v-if="roles.length === 0 && !error" class="text-sm text-muted-foreground" data-testid="probe-never">
            {{ t('destinationProbe.never') }}
        </p>

        <div v-for="role in roles" :key="role" class="flex flex-col gap-3 border-t pt-4" :data-testid="`probe-result-${role}`">
            <div class="flex items-center gap-2 flex-wrap text-sm">
                <span class="font-medium">{{ role === 'maintenance' ? t('destinationProbe.roleMaintenance') : t('destinationProbe.roleBackup') }}</span>
                <span class="text-xs text-muted-foreground">
                    {{ t('destinationProbe.testedFrom', { agent: records[role]!.agent_name || records[role]!.agent_id, when: formatDate(records[role]!.probed_at) }) }}
                </span>
                <Badge v-if="isStale(records[role]!, destination)" variant="outline" data-testid="probe-stale">
                    {{ t('destinationProbe.stale') }}
                </Badge>
            </div>

            <div class="grid gap-x-6 gap-y-2 sm:grid-cols-2">
                <div v-for="row in probeRows(records[role]!.result)" :key="row.key" class="flex flex-col gap-0.5">
                    <div class="flex items-center gap-2">
                        <span class="text-sm w-40 shrink-0">{{ t(`destinationProbe.checks.${row.key}`) }}</span>
                        <Badge variant="outline" :class="probeStatusClass(row.check.status)" :data-testid="`probe-${role}-${row.key}`">
                            {{ t(`destinationProbe.status.${row.check.status}`) }}
                        </Badge>
                    </div>
                    <p v-if="row.check.detail" class="text-xs text-muted-foreground break-words">{{ row.check.detail }}</p>
                </div>
            </div>

            <dl class="grid gap-x-6 gap-y-1 sm:grid-cols-2 text-sm">
                <template v-if="records[role]!.result.versioning">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.versioning') }}</dt>
                    <dd data-testid="probe-versioning">{{ t(`destinationProbe.versioningState.${records[role]!.result.versioning}`) }}</dd>
                </template>
                <template v-if="records[role]!.result.backend === 's3'">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.objectLock') }}</dt>
                    <dd data-testid="probe-object-lock">
                        {{ records[role]!.result.retention_mode
                            ? t('destinationProbe.retention', { mode: records[role]!.result.retention_mode, until: formatDate(records[role]!.result.retain_until) })
                            : t('destinationProbe.noRetention') }}
                    </dd>
                </template>
                <template v-if="records[role]!.result.free_bytes !== undefined">
                    <dt class="text-muted-foreground">{{ t('destinationProbe.freeSpace') }}</dt>
                    <dd>
                        {{ records[role]!.result.total_bytes
                            ? t('destinationProbe.freeOfTotal', { free: formatBytes(records[role]!.result.free_bytes ?? 0), total: formatBytes(records[role]!.result.total_bytes ?? 0) })
                            : formatBytes(records[role]!.result.free_bytes ?? 0) }}
                    </dd>
                </template>
            </dl>

            <Alert v-for="w in probeWarnings(records[role]!.result, destination)" :key="w.key" :data-testid="`probe-warning-${w.key}`">
                <AlertTriangle class="w-4 h-4" />
                <AlertDescription class="text-sm">{{ t(`destinationProbe.warnings.${w.key}`, w.params ?? {}) }}</AlertDescription>
            </Alert>
        </div>
    </div>
</template>
