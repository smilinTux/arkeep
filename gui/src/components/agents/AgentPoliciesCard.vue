<script setup lang="ts">
/**
 * AgentPoliciesCard lists the policies that back up one agent, each with its
 * schedule, its last run and its latest runs as dots, so the agent page says
 * what this machine is protected by. The policy list has no agent filter, so
 * it reads one page of policies and keeps this agent's.
 */
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ShieldCheck } from '@lucide/vue'
import { Skeleton } from '@/components/ui/skeleton'
import SectionCard from '@/components/shared/SectionCard.vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import StatusDot from '@/components/shared/StatusDot.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useLiveRefresh, type FetchOptions } from '@/composables/useLiveRefresh'
import { scheduleLabel } from '@/lib/cron'
import { formatDateTime } from '@/lib/format'
import { destinationFailureSummary, isPartial, jobOutcomeLabel } from '@/lib/jobUtils'
import { jobStatus } from '@/lib/status'
import { api } from '@/services/api'
import type { ApiResponse, Policy } from '@/types'

const props = defineProps<{ agentId: string }>()
const { t } = useI18n()

const all = ref<Policy[]>([])
const loading = ref(true)
const policies = computed(() => all.value.filter((p) => p.agent_id === props.agentId))

async function fetchPolicies({ quiet = false }: FetchOptions = {}) {
    if (!quiet) loading.value = true
    try {
        const res = await api<ApiResponse<{ items: Policy[]; total: number }>>('/api/v1/policies?limit=100&offset=0')
        all.value = Array.isArray(res.data?.items) ? res.data.items : []
    } catch {
        // Non-fatal: the card shows no policy
    } finally {
        if (!quiet) loading.value = false
    }
}

onMounted(() => fetchPolicies())
useLiveRefresh(['policies', 'jobs'], fetchPolicies)
</script>

<template>
    <SectionCard :title="t('agentTabs.policies.title')" :description="t('agentTabs.policies.description')"
        body-class="gap-0 px-0 sm:px-0 pb-2 pt-2">
        <div v-if="loading" class="flex flex-col gap-2 px-5 pb-2">
            <Skeleton v-for="n in 2" :key="n" class="h-12 w-full" />
        </div>
        <div v-else-if="policies.length === 0" class="flex items-center gap-3 px-5 py-4 text-sm text-muted-foreground">
            <ShieldCheck class="size-5 shrink-0" aria-hidden="true" />
            {{ t('agentTabs.policies.empty') }}
        </div>
        <ul v-else class="flex flex-col divide-y">
            <li v-for="policy in policies" :key="policy.id" data-testid="agent-policy"
                class="flex flex-wrap items-center gap-x-4 gap-y-1 px-5 py-3">
                <div class="min-w-0 flex-1 basis-48">
                    <RouterLink :to="{ name: 'policy-detail', params: { id: policy.id } }"
                        class="text-sm font-medium underline-offset-4 hover:underline">{{ policy.name }}</RouterLink>
                    <p class="text-xs text-muted-foreground" :title="policy.schedule">{{ scheduleLabel(policy.schedule) }}</p>
                </div>
                <StatusBadge v-if="!policy.enabled" status="idle" :label="t('common.disabled')" />
                <ul class="flex items-center gap-1.5" :aria-label="t('policies.recentRuns')">
                    <li v-for="run in [...(policy.recent_jobs ?? [])].reverse()" :key="run.id" class="flex">
                        <StatusDot :status="jobStatus(run.status, isPartial(run))" :pulse="run.status === 'running'" class="size-2.5"
                            :label="[jobOutcomeLabel(run), isPartial(run) ? destinationFailureSummary(run) : '', formatDateTime(run.started_at ?? run.created_at)].filter(Boolean).join(' · ')" />
                    </li>
                </ul>
                <span class="w-20 text-right text-xs text-muted-foreground">
                    <TimeAgo :value="policy.last_run_at" :fallback="t('policies.never')" />
                </span>
            </li>
        </ul>
    </SectionCard>
</template>
