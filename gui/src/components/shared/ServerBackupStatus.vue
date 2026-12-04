<script setup lang="ts">
// ServerBackupStatus is the dashboard line about Arkeep's own backup (ADR
// 0033), for admins: last success, next run, and a warning when the
// self-backup is off, overdue or failing, or the recovery kit is missing or
// out of date. It hides itself when the status cannot be read.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { AlertCircle, DatabaseBackup } from '@lucide/vue'
import { api } from '@/services/api'
import { formatDate } from '@/lib/jobUtils'
import type { ApiResponse, RecoveryKitStatus, SelfBackupStatus } from '@/types'

const { t } = useI18n()
const status = ref<SelfBackupStatus | null>(null)
const kit = ref<RecoveryKitStatus | null>(null)

async function load() {
    const [st, k] = await Promise.allSettled([
        api<ApiResponse<SelfBackupStatus>>('/api/v1/settings/self-backup'),
        api<ApiResponse<RecoveryKitStatus>>('/api/v1/settings/recovery-kit'),
    ])
    status.value = st.status === 'fulfilled' ? st.value.data : null
    kit.value = k.status === 'fulfilled' ? k.value.data : null
}

onMounted(load)
defineExpose({ load })

// problems lists what needs an admin's attention, most serious first.
const problems = computed<string[]>(() => {
    const out: string[] = []
    const st = status.value
    if (st) {
        if (!st.enabled) out.push(t('dashboard.serverBackup.off'))
        else if (st.overdue) out.push(t('dashboard.serverBackup.overdue'))
        else if (st.last_status === 'failed') out.push(t('dashboard.serverBackup.failed'))
    }
    if (kit.value && !kit.value.generated) out.push(t('dashboard.serverBackup.noKit'))
    else if (kit.value?.stale) out.push(t('dashboard.serverBackup.staleKit'))
    return out
})
</script>

<template>
    <Alert v-if="status" :variant="problems.length ? 'destructive' : 'default'" data-testid="server-backup-status">
        <AlertCircle v-if="problems.length" class="size-4" />
        <DatabaseBackup v-else class="size-4" />
        <AlertDescription class="flex flex-wrap items-center gap-x-2">
            <span v-if="status.enabled">
                {{ t('dashboard.serverBackup.summary', {
                    last: status.last_success_at ? formatDate(status.last_success_at) : t('settingsServerBackup.never'),
                    next: status.next_run_at ? formatDate(status.next_run_at) : t('settingsServerBackup.never'),
                }) }}
            </span>
            <span v-for="p in problems" :key="p">{{ p }}</span>
            <RouterLink to="/settings/server-backup" class="underline underline-offset-4 font-medium">
                {{ t('dashboard.serverBackup.open') }}
            </RouterLink>
        </AlertDescription>
    </Alert>
</template>
