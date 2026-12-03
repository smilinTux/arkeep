<script setup lang="ts">
/**
 * The Overview tab of a destination: is it all right (health and the reason),
 * how much it stores, when a backup last arrived, and a one-line summary of
 * retention, integrity checks and recent activity, each linking to its tab.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowRight } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import SectionCard from '@/components/shared/SectionCard.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import JobRunList from '@/components/shared/JobRunList.vue'
import RetentionRuleChips from '@/components/destinations/RetentionRuleChips.vue'
import { destinationHealth } from '@/lib/destinationHealth'
import { checkStatus } from '@/lib/status'
import { scheduleLabel } from '@/lib/cron'
import { formatBytes, formatCount, EMPTY_VALUE } from '@/lib/format'
import type { Destination, Job, Snapshot } from '@/types'
import type { DestinationTab } from './tabs'

const props = defineProps<{
    destination: Destination
    jobs: Job[]
    jobsLoading: boolean
    latestSnapshot: Snapshot | null
    snapshotTotal: number | null
    snapshotsLoading: boolean
}>()
const emit = defineEmits<{ navigate: [tab: DestinationTab] }>()

const { t } = useI18n()

const health = computed(() => destinationHealth(props.destination))
const recentJobs = computed(() => props.jobs.slice(0, 5))

const retentionState = computed(() => {
    const d = props.destination
    if (d.append_only) return t('destinationTabs.retention.appendOnly')
    if (d.retention_needs_review) return t('destinations.retentionNeedsReview')
    if (!d.retention_enabled) return t('destinationTabs.retention.off')
    return null
})
</script>

<template>
    <div class="flex flex-col gap-6">
        <!-- Health and key numbers -->
        <SectionCard data-testid="overview-summary">
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
                <StatusBadge :status="health.status" :label="health.label" class="text-sm px-2.5 py-1 [&>svg]:size-4" />
                <p class="min-w-0 basis-full text-sm text-muted-foreground sm:basis-0 sm:flex-1">{{ health.reason }}</p>
                <Button v-if="health.tab !== 'overview'" variant="ghost" size="sm" class="-mr-2"
                    @click="emit('navigate', health.tab)">
                    {{ t('destinationTabs.overview.goTo', { tab: t(`destinationTabs.tabs.${health.tab}`) }) }}
                    <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                </Button>
            </div>

            <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('destinationTabs.overview.stored') }}</dt>
                    <dd class="mt-1 text-2xl font-semibold tracking-tight tabular-nums">
                        {{ destination.repo_size_updated_at ? formatBytes(destination.repo_size_bytes) : EMPTY_VALUE }}
                    </dd>
                    <dd class="mt-0.5 text-xs text-muted-foreground">
                        <template v-if="destination.repo_size_updated_at">
                            {{ t('destinationTabs.overview.measured') }} <TimeAgo :value="destination.repo_size_updated_at" />
                        </template>
                        <template v-else>{{ t('destinationTabs.overview.notMeasured') }}</template>
                    </dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('destinationTabs.overview.lastBackup') }}</dt>
                    <dd class="mt-1 text-2xl font-semibold tracking-tight">
                        <Skeleton v-if="snapshotsLoading" class="h-8 w-24" />
                        <TimeAgo v-else :value="latestSnapshot?.created_at" :fallback="t('destinationTabs.overview.never')" />
                    </dd>
                    <dd v-if="latestSnapshot" class="mt-0.5 truncate text-xs text-muted-foreground">
                        {{ latestSnapshot.policy_name || latestSnapshot.hostname }}
                        <template v-if="latestSnapshot.agent_name"> · {{ latestSnapshot.agent_name }}</template>
                    </dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('destinationTabs.overview.snapshots') }}</dt>
                    <dd class="mt-1 text-2xl font-semibold tracking-tight tabular-nums">
                        <Skeleton v-if="snapshotsLoading" class="h-8 w-12" />
                        <template v-else>{{ formatCount(snapshotTotal) }}</template>
                    </dd>
                    <dd class="mt-0.5 text-xs">
                        <button type="button" class="text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                            @click="emit('navigate', 'snapshots')">
                            {{ t('destinationTabs.overview.viewSnapshots') }}
                        </button>
                    </dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('destinationTabs.overview.policies') }}</dt>
                    <dd class="mt-1 text-2xl font-semibold tracking-tight tabular-nums">{{ formatCount(destination.policy_count) }}</dd>
                    <dd class="mt-0.5 text-xs text-muted-foreground">{{ t('destinationTabs.overview.policiesCaption') }}</dd>
                </div>
            </dl>
        </SectionCard>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <!-- Retention summary -->
            <SectionCard :title="t('destinationDetail.retention')">
                <template #actions>
                    <Button variant="ghost" size="sm" class="-mr-2" data-testid="overview-to-retention"
                        @click="emit('navigate', 'retention')">
                        {{ t('destinationTabs.overview.details') }}
                        <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                    </Button>
                </template>
                <p v-if="retentionState" class="text-sm text-muted-foreground">{{ retentionState }}</p>
                <template v-else>
                    <RetentionRuleChips :destination="destination" />
                    <p class="text-xs text-muted-foreground">
                        {{ scheduleLabel(destination.retention_schedule) || t('destinationDetail.notScheduled') }}
                        <template v-if="destination.retention_agent_name"> · {{ destination.retention_agent_name }}</template>
                    </p>
                </template>
            </SectionCard>

            <!-- Integrity summary -->
            <SectionCard :title="t('destinationDetail.integrityCheck')">
                <template #actions>
                    <Button variant="ghost" size="sm" class="-mr-2" @click="emit('navigate', 'integrity')">
                        {{ t('destinationTabs.overview.details') }}
                        <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                    </Button>
                </template>
                <div class="flex flex-wrap items-center gap-2 text-sm">
                    <template v-if="destination.last_check_status">
                        <StatusBadge :status="checkStatus(destination.last_check_status)"
                            :label="destination.last_check_status === 'succeeded' ? t('destinationDetail.passed') : t('destinationDetail.failed')" />
                        <TimeAgo :value="destination.last_check_at" class="text-muted-foreground" />
                    </template>
                    <span v-else class="text-muted-foreground">{{ t('destinationTabs.integrity.neverChecked') }}</span>
                </div>
                <p class="text-xs text-muted-foreground">
                    {{ destination.check_enabled
                        ? (scheduleLabel(destination.check_schedule) || t('destinationDetail.notScheduled'))
                        : t('destinationTabs.integrity.notScheduledShort') }}
                </p>
            </SectionCard>
        </div>

        <!-- Recent activity -->
        <SectionCard :title="t('destinationTabs.overview.recentActivity')">
            <template #actions>
                <Button variant="ghost" size="sm" class="-mr-2" @click="emit('navigate', 'activity')">
                    {{ t('destinationTabs.overview.allActivity') }}
                    <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                </Button>
            </template>
            <JobRunList :jobs="recentJobs" :loading="jobsLoading" :empty="t('destinationDetail.noJobsDetail')" />
        </SectionCard>
    </div>
</template>
