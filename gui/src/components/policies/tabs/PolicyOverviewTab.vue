<script setup lang="ts">
/**
 * The Overview tab of a policy: did its last run work, when it runs, what it
 * backs up and where to, and its latest runs.
 */
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, Container, FolderOpen, HardDrive, Terminal } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import SectionCard from '@/components/shared/SectionCard.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import JobRunList from '@/components/shared/JobRunList.vue'
import { scheduleLabel } from '@/lib/cron'
import { formatCount } from '@/lib/format'
import { jobStatus, type Status } from '@/lib/status'
import { destinationFailureSummary, isPartial } from '@/lib/jobUtils'
import type { Job, Policy } from '@/types'
import { parseSources, type PolicyTab } from './tabs'

const props = defineProps<{
    policy: Policy
    jobs: Job[]
    jobsLoading: boolean
    snapshotTotal: number | null
    snapshotsLoading: boolean
}>()
const emit = defineEmits<{ navigate: [tab: PolicyTab] }>()

const { t } = useI18n()

const sources = computed(() => parseSources(props.policy.sources))
const destinations = computed(() => [...(props.policy.destinations ?? [])].sort((a, b) => a.priority - b.priority))

// The last backup says whether the policy works; one running now is shown as
// running. The jobs also hold the policy's restore tests, which have a section
// of their own.
const health = computed((): { status: Status; label: string; reason: string } => {
    if (!props.policy.enabled) {
        return { status: 'idle', label: t('common.disabled'), reason: t('policyTabs.health.disabledReason') }
    }
    const last = props.jobs.find((job) => job.type === 'backup')
    // Many restore tests can push the last backup out of the list.
    if (!last && props.policy.last_run_at) return { status: 'idle', label: t('policyTabs.health.other'), reason: t('policyTabs.health.otherReason') }
    if (!last) return { status: 'idle', label: t('policyTabs.health.neverRun'), reason: t('policyTabs.health.neverRunReason') }
    // A partial success saved a copy: it is not a failure.
    if (isPartial(last)) {
        return {
            status: jobStatus(last.status, true),
            label: t('policyTabs.health.partial'),
            reason: t('policyTabs.health.partialReason', { summary: destinationFailureSummary(last) || t('status.partial') }),
        }
    }
    const status = jobStatus(last.status)
    const key = status === 'healthy' ? 'ok' : status === 'failing' ? 'failed' : status === 'running' ? 'running' : 'other'
    return { status, label: t(`policyTabs.health.${key}`), reason: t(`policyTabs.health.${key}Reason`) }
})

function sourceTypeLabel(type: string): string {
    if (type === 'directory') return t('policySheet.directory')
    if (type === 'docker-volume') return t('policySheet.dockerVolume')
    if (type === 'command') return t('policySheet.commandStdin')
    return type
}
</script>

<template>
    <div class="flex flex-col gap-6">
        <SectionCard data-testid="policy-summary">
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
                <StatusBadge :status="health.status" :label="health.label" class="text-sm px-2.5 py-1 [&>svg]:size-4" />
                <p class="min-w-0 basis-full text-sm text-muted-foreground sm:basis-0 sm:flex-1">{{ health.reason }}</p>
            </div>
            <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('policyDetail.schedule') }}</dt>
                    <dd class="mt-1 text-base font-semibold" :title="policy.schedule">{{ scheduleLabel(policy.schedule) }}</dd>
                    <dd class="mt-0.5 font-mono text-xs text-muted-foreground">{{ policy.schedule }}</dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('policyDetail.lastRun') }}</dt>
                    <dd class="mt-1 text-base font-semibold">
                        <TimeAgo :value="policy.last_run_at" :fallback="t('policies.never')" />
                    </dd>
                    <dd v-if="policy.last_run_at" class="mt-0.5 text-xs text-muted-foreground">
                        <TimeAgo :value="policy.last_run_at" mode="absolute" />
                    </dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('policyDetail.nextRun') }}</dt>
                    <dd class="mt-1 text-base font-semibold">
                        <TimeAgo :value="policy.enabled ? policy.next_run_at : null" :fallback="t('policyTabs.overview.notScheduled')" />
                    </dd>
                    <dd v-if="policy.enabled && policy.next_run_at" class="mt-0.5 text-xs text-muted-foreground">
                        <TimeAgo :value="policy.next_run_at" mode="absolute" />
                    </dd>
                </div>
                <div class="rounded-lg bg-muted/50 p-4">
                    <dt class="text-xs text-muted-foreground">{{ t('policyTabs.overview.snapshots') }}</dt>
                    <dd class="mt-1 text-base font-semibold tabular-nums">
                        <Skeleton v-if="snapshotsLoading" class="h-6 w-10" />
                        <template v-else>{{ formatCount(snapshotTotal) }}</template>
                    </dd>
                    <dd class="mt-0.5 text-xs">
                        <button type="button" class="text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                            @click="emit('navigate', 'snapshots')">
                            {{ t('policyTabs.overview.viewSnapshots') }}
                        </button>
                    </dd>
                </div>
            </dl>
        </SectionCard>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <SectionCard :title="t('policyDetail.sources')" :description="t('policyTabs.overview.sourcesHelp')">
                <p v-if="sources.length === 0" class="text-sm text-muted-foreground">{{ t('policyDetail.noSources') }}</p>
                <ul v-else class="flex flex-col gap-2">
                    <li v-for="(src, idx) in sources" :key="idx" class="flex items-start gap-3 rounded-lg bg-muted/50 px-3 py-2.5">
                        <Container v-if="src.type === 'docker-volume'" class="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        <Terminal v-else-if="src.type === 'command'" class="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        <FolderOpen v-else class="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        <div class="min-w-0">
                            <!-- The server sends a command source's command to admins only. -->
                            <p v-if="src.type === 'command' && !src.path" class="text-sm italic text-muted-foreground"
                                data-testid="command-hidden">{{ t('policyDetail.commandHidden') }}</p>
                            <p v-else class="break-all font-mono text-xs leading-5">{{ src.path }}</p>
                            <p class="text-xs text-muted-foreground">{{ src.label || sourceTypeLabel(src.type) }}</p>
                        </div>
                    </li>
                </ul>
            </SectionCard>

            <SectionCard :title="t('policyDetail.destinations')" :description="t('policyTabs.overview.destinationsHelp')">
                <p v-if="destinations.length === 0" class="text-sm text-muted-foreground">{{ t('policyDetail.noDestinations') }}</p>
                <ol v-else class="flex flex-col gap-2">
                    <li v-for="(dest, i) in destinations" :key="dest.destination_id">
                        <RouterLink :to="{ name: 'destination-detail', params: { id: dest.destination_id } }" data-testid="policy-destination"
                            class="flex items-center gap-3 rounded-lg bg-muted/50 px-3 py-2.5 transition-colors hover:bg-muted">
                            <span class="flex size-6 shrink-0 items-center justify-center rounded-full bg-background text-xs font-semibold tabular-nums ring-1 ring-border">
                                {{ i + 1 }}
                            </span>
                            <HardDrive class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                            <span class="min-w-0 flex-1 truncate text-sm font-medium">{{ dest.destination_name || dest.destination_id }}</span>
                            <span v-if="i === 0 && destinations.length > 1" class="text-xs text-muted-foreground">{{ t('policyTabs.overview.primary') }}</span>
                        </RouterLink>
                    </li>
                </ol>
            </SectionCard>
        </div>

        <SectionCard :title="t('policyTabs.overview.recentRuns')">
            <template #actions>
                <Button variant="ghost" size="sm" class="-mr-2" @click="emit('navigate', 'activity')">
                    {{ t('destinationTabs.overview.allActivity') }}
                    <ArrowRight class="w-4 h-4 ml-1" aria-hidden="true" />
                </Button>
            </template>
            <JobRunList :jobs="jobs.slice(0, 5)" :loading="jobsLoading" :show-target="false"
                :empty="t('policyDetail.noJobsDetail')" />
        </SectionCard>
    </div>
</template>
