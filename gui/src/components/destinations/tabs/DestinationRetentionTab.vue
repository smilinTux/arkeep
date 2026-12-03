<script setup lang="ts">
/**
 * The Retention tab of a destination: which snapshots its sweeps keep, when
 * they and the prune run and on which agent, which snapshots they cover (the
 * scope, with its preview), and how the last sweeps went.
 */
import { useI18n } from 'vue-i18n'
import { AlertTriangle, Info, Loader2, PencilLine, Play } from '@lucide/vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import SectionCard from '@/components/shared/SectionCard.vue'
import FactItem from '@/components/shared/FactItem.vue'
import JobRunList from '@/components/shared/JobRunList.vue'
import RetentionRuleChips from '@/components/destinations/RetentionRuleChips.vue'
import DestinationRetentionOptionsSummary from '@/components/destinations/DestinationRetentionOptionsSummary.vue'
import DestinationRetentionScopeSection from '@/components/destinations/DestinationRetentionScopeSection.vue'
import { describeScope } from '@/lib/retentionScope'
import { useAuthStore } from '@/stores/auth'
import { scheduleLabel } from '@/lib/cron'
import { EMPTY_VALUE } from '@/lib/format'
import type { Destination } from '@/types'
import { useDestinationJobs } from './useDestinationJobs'

const props = defineProps<{
    destination: Destination
    /** A retention run is being started. */
    running: boolean
}>()
const emit = defineEmits<{
    edit: []
    run: []
    /** "Run prune now" started a prune job. */
    pruneTriggered: []
    error: [message: string]
    /** The retention scope changed. */
    changed: []
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const { jobs, loading } = useDestinationJobs(() => props.destination.id, 'retention')
</script>

<template>
    <div class="flex flex-col gap-6">
        <Alert v-if="destination.append_only" data-testid="retention-append-only">
            <Info aria-hidden="true" />
            <AlertTitle>{{ t('destinationTabs.retention.appendOnly') }}</AlertTitle>
            <AlertDescription>{{ t('destinationDetail.appendOnlyWarning') }}</AlertDescription>
        </Alert>

        <Alert v-else-if="destination.retention_needs_review" variant="warning">
            <AlertTriangle aria-hidden="true" />
            <AlertTitle>{{ t('destinations.retentionNeedsReview') }}</AlertTitle>
            <AlertDescription class="flex flex-col items-start gap-3">
                {{ t('destinationDetail.needsReviewWarning') }}
                <Button v-if="authStore.isAdmin" variant="outline" size="sm" @click="emit('edit')">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.configureRetention') }}
                </Button>
            </AlertDescription>
        </Alert>

        <SectionCard v-else-if="!destination.retention_enabled" :title="t('destinationDetail.retention')"
            data-testid="retention-off">
            <p class="text-sm text-muted-foreground">{{ t('destinationDetail.retentionNotConfigured') }}</p>
            <p class="text-sm text-muted-foreground">{{ t('destinationTabs.retention.offHelp') }}</p>
            <Button v-if="authStore.isAdmin" variant="outline" size="sm" class="self-start" @click="emit('edit')">
                <PencilLine class="w-4 h-4 mr-1.5" />
                {{ t('destinationDetail.configureRetention') }}
            </Button>
        </SectionCard>

        <SectionCard v-else :title="t('destinationTabs.retention.keepRules')"
            :description="t('destinationTabs.retention.keepRulesHelp')">
            <template v-if="authStore.isAdmin" #actions>
                <Button variant="outline" size="sm" :disabled="running" data-testid="tab-run-retention" @click="emit('run')">
                    <Loader2 v-if="running" class="w-4 h-4 mr-1.5 motion-safe:animate-spin" />
                    <Play v-else class="w-4 h-4 mr-1.5" />
                    {{ t('destinationDetail.runRetentionNow') }}
                </Button>
                <Button variant="ghost" size="sm" @click="emit('edit')">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('common.edit') }}
                </Button>
            </template>
            <RetentionRuleChips :destination="destination" />
            <DestinationRetentionOptionsSummary :destination="destination" :is-admin="authStore.isAdmin"
                class="border-t pt-4" @triggered="emit('pruneTriggered')" @error="emit('error', $event)" />
            <dl class="grid grid-cols-1 gap-4 border-t pt-4 sm:grid-cols-2">
                <FactItem :label="t('destinationDetail.schedule')">
                    <span :title="destination.retention_schedule">
                        {{ scheduleLabel(destination.retention_schedule) || t('destinationDetail.notScheduled') }}
                    </span>
                </FactItem>
                <FactItem :label="t('destinationTabs.runsOn')" :value="destination.retention_agent_name || EMPTY_VALUE" />
                <FactItem :label="t('retentionScope.title')" class="sm:col-span-2">
                    <span class="font-normal" data-testid="retention-scope-line">{{ describeScope(destination) }}</span>
                </FactItem>
            </dl>
        </SectionCard>

        <DestinationRetentionScopeSection
            v-if="authStore.isAdmin && destination.retention_enabled && !destination.append_only && !destination.retention_needs_review"
            :destination="destination" @changed="emit('changed')" />

        <SectionCard v-if="!destination.append_only" :title="t('destinationTabs.retention.history')">
            <JobRunList :jobs="jobs" :loading="loading" :show-type="false" :show-target="false"
                :empty="t('destinationTabs.retention.noHistory')" />
        </SectionCard>
    </div>
</template>
