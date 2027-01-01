<script setup lang="ts">
/**
 * RestoreTestSection shows the automatic restore tests of a policy (ADR 0033):
 * the settings, the last result on each destination and, for admins, a button
 * that runs the tests now.
 */
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { FlaskConical, Loader2 } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { useAuthStore } from '@/stores/auth'
import { api, apiErrorMessage } from '@/services/api'
import { scheduleLabel } from '@/lib/cron'
import { formatDate } from '@/lib/jobUtils'
import {
    notTestedSince, restoreTestAmount, restoreTestBadge, restoreTestLimitLabel, restoreTestModeLabel,
    restoreTestProblems,
} from '@/lib/restoreTest'
import type { ApiResponse, Job, JobDestination, Policy, RestoreTestTriggerResponse } from '@/types'

const props = defineProps<{ policy: Policy }>()
const emit = defineEmits<{ triggered: [] }>()

const { t } = useI18n()
const authStore = useAuthStore()

// What each last test restored, and why it did not pass, by job ID. The policy
// carries only the result; the rest is on the job, which may be gone by now.
const jobResults = ref<Record<string, JobDestination>>({})

const lastJobIds = computed(() =>
    props.policy.destinations.map(d => d.last_restore_test_job_id).filter(id => id !== '').join(' '))

watch(lastJobIds, async (ids) => {
    const missing = ids.split(' ').filter(id => id !== '' && !jobResults.value[id])
    const found = await Promise.allSettled(missing.map(id => api<ApiResponse<Job>>(`/api/v1/jobs/${id}`)))
    found.forEach((res, i) => {
        const dest = res.status === 'fulfilled' ? res.value.data.destinations?.[0] : undefined
        if (dest) jobResults.value[missing[i]!] = dest
    })
}, { immediate: true })

const running = ref(false)
const runError = ref('')
const runResult = ref<RestoreTestTriggerResponse | null>(null)

async function run() {
    running.value = true
    runError.value = ''
    runResult.value = null
    try {
        const res = await api<ApiResponse<RestoreTestTriggerResponse>>(
            `/api/v1/policies/${props.policy.id}/trigger-restore-test`, { method: 'POST' })
        runResult.value = res.data
        emit('triggered')
    } catch (e: unknown) {
        runError.value = apiErrorMessage(e, t('restoreTest.runFailed'))
    } finally {
        running.value = false
    }
}
</script>

<template>
    <div class="border rounded-md p-4 flex flex-col gap-3" data-testid="restore-test">
        <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="text-sm font-semibold">{{ t('restoreTest.title') }}</h2>
            <Button v-if="authStore.isAdmin && policy.restore_test_mode !== 'off'" variant="outline" size="sm"
                :disabled="running" data-testid="run-restore-test" @click="run">
                <Loader2 v-if="running" class="w-4 h-4 mr-1.5 animate-spin" />
                <FlaskConical v-else class="w-4 h-4 mr-1.5" />
                {{ t('restoreTest.runNow') }}
            </Button>
        </div>

        <p v-if="policy.restore_test_mode === 'off'" class="text-sm text-muted-foreground">
            {{ t('restoreTest.offDetail') }}
        </p>
        <template v-else>
            <p class="text-sm text-muted-foreground">
                <span class="text-foreground">{{ restoreTestModeLabel(policy.restore_test_mode) }}</span>,
                <span :title="policy.restore_test_schedule">{{ scheduleLabel(policy.restore_test_schedule) }}</span>,
                {{ restoreTestLimitLabel(policy.restore_test_max_bytes) }}
            </p>

            <div v-if="policy.restore_test_overdue" class="flex flex-wrap items-center gap-2 text-sm"
                data-testid="restore-test-overdue">
                <StatusBadge status="stale" :label="t('restoreTest.overdue')" />
                <span>{{ notTestedSince(policy.last_restore_test_passed_at) }}</span>
            </div>

            <Alert v-if="runError" variant="destructive">
                <AlertDescription>{{ runError }}</AlertDescription>
            </Alert>
            <ul v-if="runResult" class="flex flex-col gap-1 rounded-md bg-muted/50 px-3 py-2 text-sm" role="status"
                data-testid="restore-test-run">
                <li v-for="job in runResult.jobs" :key="job.destination_id">
                    {{ t('restoreTest.started', { destination: job.destination_name }) }}
                    <RouterLink :to="{ name: 'job-detail', params: { id: job.job_id } }"
                        class="text-xs underline underline-offset-4 text-muted-foreground hover:text-foreground">
                        {{ t('restoreTest.viewJob') }}
                    </RouterLink>
                </li>
                <li v-for="skip in runResult.skipped" :key="skip.destination_id">
                    {{ t('restoreTest.notStarted', { destination: skip.destination_name, reason: skip.reason }) }}
                </li>
            </ul>

            <ul class="flex flex-col divide-y">
                <li v-for="dest in policy.destinations" :key="dest.destination_id"
                    class="flex flex-col gap-1 py-2 first:pt-0 last:pb-0 text-sm" data-testid="restore-test-destination">
                    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                        <span class="font-medium break-all">{{ dest.destination_name || dest.destination_id }}</span>
                        <StatusBadge v-bind="restoreTestBadge(dest.last_restore_test_status)" />
                        <span v-if="dest.last_restore_test_at" class="text-muted-foreground">
                            {{ formatDate(dest.last_restore_test_at) }}
                        </span>
                        <span v-if="jobResults[dest.last_restore_test_job_id]?.restore_test?.files" class="text-muted-foreground">
                            {{ restoreTestAmount(jobResults[dest.last_restore_test_job_id]!.restore_test!) }}
                        </span>
                        <RouterLink v-if="dest.last_restore_test_job_id"
                            :to="{ name: 'job-detail', params: { id: dest.last_restore_test_job_id } }"
                            class="text-xs underline underline-offset-4 text-muted-foreground hover:text-foreground">
                            {{ t('restoreTest.viewJob') }}
                        </RouterLink>
                    </div>
                    <p v-for="problem in restoreTestProblems(jobResults[dest.last_restore_test_job_id]?.error ?? '')"
                        :key="problem" class="text-xs text-muted-foreground wrap-anywhere">{{ problem }}</p>
                    <p v-if="dest.last_restore_test_status && dest.last_restore_test_status !== 'passed'"
                        class="text-xs text-muted-foreground">
                        {{ dest.last_restore_test_passed_at
                            ? t('restoreTest.lastPassed', { date: formatDate(dest.last_restore_test_passed_at) })
                            : t('restoreTest.neverPassed') }}
                    </p>
                </li>
            </ul>
        </template>
    </div>
</template>
