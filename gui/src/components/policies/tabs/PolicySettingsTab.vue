<script setup lang="ts">
/**
 * The Settings tab of a policy: the options that shape each run (excludes,
 * hooks, resume, bandwidth, notifications, pings and the overdue alert),
 * read-only, with Edit for admins.
 * Hook commands are never shown here: only their names.
 */
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { PencilLine } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import SectionCard from '@/components/shared/SectionCard.vue'
import FactItem from '@/components/shared/FactItem.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useAuthStore } from '@/stores/auth'
import { EMPTY_VALUE } from '@/lib/format'
import { splitRateKiB } from '@/lib/validation'
import { staleMode } from '@/lib/staleness'
import type { NotifyOverride, Policy } from '@/types'
import { hookName, parseStringList } from './tabs'

const props = defineProps<{ policy: Policy }>()
const emit = defineEmits<{ edit: [] }>()

const { t } = useI18n()
const authStore = useAuthStore()

const excludes = computed(() => parseStringList(props.policy.exclude_patterns))
const markers = computed(() => parseStringList(props.policy.exclude_if_present))
const excludesAnything = computed(() =>
    excludes.value.length > 0 || markers.value.length > 0 || !!props.policy.exclude_caches || !!props.policy.one_file_system)
const preHook = computed(() => hookName(props.policy.hook_pre_backup))
const postHook = computed(() => hookName(props.policy.hook_post_backup))

function hookLabel(name: string | null): string {
    if (name === null) return t('policyTabs.settings.none')
    return name || t('policyTabs.settings.unnamedHook')
}

// rateLabel shows a stored rate limit in its largest whole unit.
function rateLabel(kib: number | undefined): string {
    if (!kib || kib <= 0) return t('policyTabs.settings.unlimited')
    const { amount, unit } = splitRateKiB(kib)
    return `${amount} ${unit}/s`
}

// overdueLabel describes the policy's staleness alert.
function overdueLabel(): string {
    const p = props.policy
    const mode = staleMode(p.stale_after_hours)
    if (mode === 'off') return t('staleAlert.off')
    if (mode === 'custom') return t('policyTabs.settings.overdueHours', { hours: p.stale_after_hours })
    return p.stale_limit_hours > 0
        ? t('policyTabs.settings.overdueAuto', { hours: p.stale_limit_hours })
        : t('staleAlert.auto')
}

function onOff(on: boolean | undefined): string {
    return on ? t('policyTabs.settings.on') : t('policyTabs.settings.off')
}

function notifyLabel(v: NotifyOverride | undefined): string {
    if (v === 'always') return t('policySheet.notifyAlways')
    if (v === 'never') return t('policySheet.notifyNever')
    return t('policySheet.notifyInherit')
}
</script>

<template>
    <div class="flex flex-col gap-6">
        <SectionCard :title="t('policyTabs.settings.runs')">
            <template v-if="authStore.isAdmin" #actions>
                <Button variant="outline" size="sm" data-testid="policy-settings-edit" @click="emit('edit')">
                    <PencilLine class="w-4 h-4 mr-1.5" />
                    {{ t('common.edit') }}
                </Button>
            </template>
            <dl class="grid grid-cols-1 gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
                <FactItem :label="t('policyTabs.settings.agent')">
                    <RouterLink v-if="policy.agent_id" :to="{ name: 'agent-detail', params: { id: policy.agent_id } }"
                        class="text-primary-text underline-offset-4 hover:underline">{{ policy.agent_name || policy.agent_id }}</RouterLink>
                    <template v-else>{{ EMPTY_VALUE }}</template>
                </FactItem>
                <FactItem :label="t('policyTabs.settings.state')"
                    :value="policy.enabled ? t('common.enabled') : t('common.disabled')" />
                <FactItem :label="t('policyTabs.settings.resume')"
                    :value="policy.resume_interrupted ? t('policyTabs.settings.resumeOn') : t('policyTabs.settings.resumeOff')" />
                <FactItem :label="t('policySheet.preBackup')" :value="hookLabel(preHook)" />
                <FactItem :label="t('policySheet.postBackup')" :value="hookLabel(postHook)" />
                <FactItem :label="t('policyTabs.settings.healthcheck')"
                    :value="policy.healthcheck_url ? t('policyTabs.settings.healthcheckOn') : t('policyTabs.settings.none')" />
                <FactItem :label="t('policySheet.uploadLimit')" :value="rateLabel(policy.limit_upload_kib)" data-testid="policy-upload-limit" />
                <FactItem :label="t('policySheet.downloadLimit')" :value="rateLabel(policy.limit_download_kib)" />
                <FactItem :label="t('policySheet.staleAlert')" :value="overdueLabel()" data-testid="policy-overdue" />
            </dl>
        </SectionCard>

        <SectionCard :title="t('policyTabs.settings.excludes')" :description="t('policyTabs.settings.excludesHelp')">
            <div v-if="excludesAnything" class="flex flex-col gap-5">
                <ul v-if="excludes.length" class="flex flex-wrap gap-1.5" data-testid="policy-excludes">
                    <li v-for="p in excludes" :key="p" class="rounded-md border bg-background px-2 py-1 font-mono text-xs">{{ p }}</li>
                </ul>
                <div v-if="markers.length" class="flex flex-col gap-2">
                    <p class="text-xs font-medium text-muted-foreground">{{ t('policySheet.excludeIfPresent') }}</p>
                    <ul class="flex flex-wrap gap-1.5" data-testid="policy-exclude-markers">
                        <li v-for="m in markers" :key="m" class="rounded-md border bg-background px-2 py-1 font-mono text-xs">{{ m }}</li>
                    </ul>
                </div>
                <dl class="grid grid-cols-1 gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
                    <FactItem :label="t('policySheet.excludeCaches')" :value="onOff(policy.exclude_caches)" />
                    <FactItem :label="t('policySheet.oneFileSystem')" :value="onOff(policy.one_file_system)" />
                </dl>
            </div>
            <p v-else class="text-sm text-muted-foreground">{{ t('policyTabs.settings.noExcludes') }}</p>
        </SectionCard>

        <SectionCard :title="t('policyTabs.settings.notifications')">
            <dl class="grid grid-cols-1 gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
                <FactItem :label="t('policyTabs.settings.onSuccess')" :value="notifyLabel(policy.notify_on_success)" />
                <FactItem :label="t('policyTabs.settings.onFailure')" :value="notifyLabel(policy.notify_on_failure)" />
            </dl>
        </SectionCard>

        <dl class="grid grid-cols-2 gap-6 px-1 text-muted-foreground sm:grid-cols-3">
            <FactItem :label="t('policyDetail.created')"><TimeAgo :value="policy.created_at" mode="absolute" /></FactItem>
            <FactItem :label="t('destinationTabs.settings.updated')"><TimeAgo :value="policy.updated_at" mode="absolute" /></FactItem>
        </dl>
    </div>
</template>
