<script setup lang="ts">
/**
 * The Integrity tab of a destination: how deep and how often restic check
 * reads the repository, the result of the last check, when all of its data
 * was last read, and the latest checks with how much each one read.
 */
import { useI18n } from 'vue-i18n'
import { AlertTriangle, Loader2, PencilLine, ShieldCheck } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import SectionCard from '@/components/shared/SectionCard.vue'
import FactItem from '@/components/shared/FactItem.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import JobRunList from '@/components/shared/JobRunList.vue'
import { useAuthStore } from '@/stores/auth'
import { checkStatus } from '@/lib/status'
import { scheduleLabel } from '@/lib/cron'
import { EMPTY_VALUE } from '@/lib/format'
import { checkParamsLabel } from '@/lib/check'
import type { Destination } from '@/types'
import { useDestinationJobs } from './useDestinationJobs'

const props = defineProps<{
    destination: Destination
    /** A check is being started. */
    running: boolean
}>()
const emit = defineEmits<{ edit: []; run: [] }>()

const { t } = useI18n()
const authStore = useAuthStore()
const { jobs, loading } = useDestinationJobs(() => props.destination.id, 'check')

function depthLabel(d: Destination): string {
    switch (d.check_mode) {
        case 'structure': return t('destinationDetail.checkStructure')
        case 'full': return t('destinationDetail.checkFull')
        case 'rolling': return t('destinationDetail.checkRolling', { parts: d.check_rolling_parts, next: d.check_rolling_next })
        default: return t('destinationDetail.checkSubset', { percent: d.check_subset_percent })
    }
}
</script>

<template>
    <div class="flex flex-col gap-6">
        <SectionCard :title="t('destinationTabs.integrity.lastCheck')" data-testid="integrity-last-check">
            <template v-if="authStore.isAdmin && destination.retention_agent_id" #actions>
                <Button variant="outline" size="sm" :disabled="running" data-testid="tab-run-check" @click="emit('run')">
                    <Loader2 v-if="running" class="w-4 h-4 mr-1.5 motion-safe:animate-spin" />
                    <ShieldCheck v-else class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.runCheckNow') }}
                </Button>
            </template>
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
                <template v-if="destination.last_check_status">
                    <StatusBadge :status="checkStatus(destination.last_check_status)" class="text-sm px-2.5 py-1 [&>svg]:size-4"
                        :label="destination.last_check_status === 'succeeded' ? t('destinationDetail.passed') : t('destinationDetail.failed')" />
                    <span class="text-sm text-muted-foreground"><TimeAgo :value="destination.last_check_at" mode="absolute" /></span>
                    <RouterLink v-if="destination.last_check_job_id"
                        :to="{ name: 'job-detail', params: { id: destination.last_check_job_id } }"
                        class="text-sm text-primary-text underline-offset-4 hover:underline">
                        {{ t('destinationDetail.viewJob') }}
                    </RouterLink>
                </template>
                <span v-else class="text-sm text-muted-foreground">{{ t('destinationTabs.integrity.neverChecked') }}</span>
            </div>
            <p v-if="destination.last_check_status === 'failed'" class="text-sm text-muted-foreground">
                {{ t('destinationTabs.integrity.failedHelp') }}
            </p>
        </SectionCard>

        <SectionCard :title="t('destinationTabs.integrity.schedule')">
            <template v-if="authStore.isAdmin" #actions>
                <Button variant="ghost" size="sm" @click="emit('edit')">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('common.edit') }}
                </Button>
            </template>
            <p v-if="!destination.check_enabled" class="text-sm text-muted-foreground">
                {{ t('destinationDetail.checksDisabled') }}
            </p>
            <dl v-else class="grid grid-cols-1 gap-4 sm:grid-cols-3">
                <FactItem :label="t('destinationDetail.depth')" :value="depthLabel(destination)" />
                <FactItem :label="t('destinationDetail.schedule')">
                    <span :title="destination.check_schedule">
                        {{ scheduleLabel(destination.check_schedule) || t('destinationDetail.notScheduled') }}
                    </span>
                </FactItem>
                <FactItem :label="t('destinationTabs.runsOn')" :value="destination.retention_agent_name || EMPTY_VALUE" />
                <!-- When all pack data was last read without error: a full check or a
                     completed rolling cycle. -->
                <FactItem v-if="destination.check_mode === 'rolling' || destination.last_full_coverage_at"
                    :label="t('destinationDetail.fullCoverage')" class="sm:col-span-3" data-testid="full-coverage">
                    <TimeAgo v-if="destination.last_full_coverage_at" :value="destination.last_full_coverage_at" mode="absolute" />
                    <span v-else class="font-normal text-muted-foreground">{{ t('destinationDetail.fullCoverageNever') }}</span>
                </FactItem>
            </dl>
            <Alert v-if="destination.check_enabled && !destination.retention_agent_id" variant="warning">
                <AlertTriangle aria-hidden="true" />
                <AlertDescription>{{ t('destinationDetail.noMaintenanceAgent') }}</AlertDescription>
            </Alert>
            <Alert v-else-if="destination.check_enabled && !destination.check_schedule" variant="warning" data-testid="no-check-schedule">
                <AlertTriangle aria-hidden="true" />
                <AlertDescription>{{ t('destinationTabs.health.noCheckScheduleReason') }}</AlertDescription>
            </Alert>
        </SectionCard>

        <SectionCard :title="t('destinationTabs.integrity.history')" data-testid="check-history">
            <JobRunList :jobs="jobs" :loading="loading" :show-type="false" :show-target="false"
                :detail="checkParamsLabel" :empty="t('destinationTabs.integrity.noHistory')" />
        </SectionCard>
    </div>
</template>
