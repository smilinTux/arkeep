<script setup lang="ts">
/**
 * AttentionList names every policy that needs a look, worst first: what,
 * where, why and since when, with the one action that helps most. A failing
 * or partial backup opens its job (the error is there); a partial one can
 * open the failing destination; a stale one can run now (admins). An overdue
 * retention sweep or integrity check of a destination opens the destination
 * and can run now (admins). The server's own backup (admins only) opens its
 * settings, its failed job, and can run now.
 */
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Play } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { ApiResponse, TriggerResponse } from '@/types'
import type { AttentionItem } from '@/lib/fleetHealth'
import { formatDateTime } from '@/lib/format'
import { statusIcon, statusName, type Status } from '@/lib/status'

defineProps<{ items: AttentionItem[] }>()

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()

const TEXT: Record<Status, string> = {
    healthy: 'text-status-healthy',
    warning: 'text-status-warning',
    failing: 'text-status-failing',
    stale: 'text-status-stale',
    running: 'text-status-running',
    idle: 'text-muted-foreground',
}
const SOFT: Record<Status, string> = {
    healthy: 'bg-status-healthy-soft',
    warning: 'bg-status-warning-soft',
    failing: 'bg-status-failing-soft',
    stale: 'bg-status-stale-soft',
    running: 'bg-status-running-soft',
    idle: 'bg-muted',
}

/** A partial success has a copy: running it again is not the fix. */
function canRun(item: AttentionItem): boolean {
    return auth.isAdmin && item.status !== 'warning'
}

/** The name an item's buttons are labelled with. */
function itemName(item: AttentionItem): string {
    if (item.serverBackup) return t('dashboard.fleet.serverBackup')
    return item.policy?.name ?? item.maintenance?.destination.name ?? ''
}

function runLabel(item: AttentionItem): string {
    if (!item.maintenance) return t('dashboard.fleet.runNowOf', { name: itemName(item) })
    return item.maintenance.kind === 'retention'
        ? t('dashboard.fleet.runRetentionOf', { name: itemName(item) })
        : t('dashboard.fleet.runCheckOf', { name: itemName(item) })
}

function runURL(item: AttentionItem): string {
    if (item.serverBackup) return '/api/v1/settings/self-backup/run'
    if (!item.maintenance) return `/api/v1/policies/${item.policy!.policy_id}/trigger`
    const action = item.maintenance.kind === 'retention' ? 'trigger-retention' : 'trigger-check'
    return `/api/v1/destinations/${item.maintenance.destination.destination_id}/${action}`
}

const starting = ref<string | null>(null)
const errors = ref<Record<string, string>>({})

async function runNow(item: AttentionItem) {
    starting.value = item.key
    errors.value = { ...errors.value, [item.key]: '' }
    try {
        const res = await api<ApiResponse<TriggerResponse>>(runURL(item), { method: 'POST' })
        await router.push(`/jobs/${res.data.job_id}`)
    } catch (e) {
        errors.value = { ...errors.value, [item.key]: apiErrorMessage(e, t('dashboard.fleet.runFailed', { name: itemName(item) })) }
    } finally {
        starting.value = null
    }
}
</script>

<template>
    <ul class="@container divide-y" data-testid="attention-list">
        <li v-for="item in items" :key="item.key" class="flex flex-col gap-2.5 px-4 py-3 @2xl:flex-row @2xl:items-center @2xl:gap-4"
            :data-status="item.status">
            <div class="flex min-w-0 flex-1 items-start gap-3">
                <span class="mt-0.5 grid size-7 shrink-0 place-items-center rounded-full" :class="SOFT[item.status]">
                    <component :is="statusIcon(item.status)" class="size-4" :class="TEXT[item.status]" aria-hidden="true" />
                </span>
                <div class="min-w-0">
                    <p class="text-sm">
                        <span class="sr-only">{{ statusName(item.status) }}: </span>
                        <RouterLink v-if="item.serverBackup" to="/settings/server-backup"
                            class="font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:underline">{{ t('dashboard.fleet.serverBackup') }}</RouterLink>
                        <i18n-t v-else-if="item.maintenance" keypath="dashboard.fleet.maintenanceOn" tag="span" scope="global" class="text-muted-foreground">
                            <template #kind>
                                <span class="text-foreground">{{ t(`dashboard.fleet.kind.${item.maintenance.kind}`) }}</span>
                            </template>
                            <template #destination>
                                <RouterLink :to="`/destinations/${item.maintenance.destination.destination_id}`"
                                    class="font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:underline">{{ item.maintenance.destination.name }}</RouterLink>
                            </template>
                        </i18n-t>
                        <i18n-t v-else-if="item.policy && item.machine" keypath="dashboard.fleet.policyOnMachine" tag="span" scope="global" class="text-muted-foreground">
                            <template #policy>
                                <RouterLink :to="`/policies/${item.policy.policy_id}`"
                                    class="font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:underline">{{ item.policy.name }}</RouterLink>
                            </template>
                            <template #machine>
                                <RouterLink :to="`/agents/${item.machine.agent_id}`"
                                    class="text-foreground underline-offset-4 outline-none hover:underline focus-visible:underline">{{ item.machine.name }}</RouterLink>
                            </template>
                        </i18n-t>
                    </p>
                    <p class="mt-0.5 text-xs font-medium" :class="TEXT[item.status]"
                        :title="item.since ? t('dashboard.fleet.since', { date: formatDateTime(item.since) }) : undefined">
                        {{ item.reason }}
                    </p>
                    <p v-if="errors[item.key]" class="mt-1 text-xs text-destructive" role="alert">{{ errors[item.key] }}</p>
                </div>
            </div>

            <!-- The action that helps most first, outlined; a second one quieter -->
            <div class="flex shrink-0 flex-wrap gap-2 pl-10 @2xl:pl-0">
                <Button v-if="item.jobId" size="sm" variant="outline" as-child>
                    <RouterLink :to="`/jobs/${item.jobId}`" :aria-label="t('dashboard.fleet.openJobOf', { name: itemName(item) })">
                        {{ t('dashboard.fleet.openJob') }}
                    </RouterLink>
                </Button>
                <Button v-if="canRun(item)" size="sm" :variant="item.jobId ? 'ghost' : 'outline'"
                    :disabled="starting !== null" :aria-label="runLabel(item)"
                    @click="runNow(item)">
                    <Play aria-hidden="true" :class="{ 'motion-safe:animate-pulse': starting === item.key }" />
                    {{ t('dashboard.fleet.runNow') }}
                </Button>
                <Button v-if="item.destinationId" size="sm" :variant="item.maintenance && !canRun(item) ? 'outline' : 'ghost'" as-child>
                    <RouterLink :to="`/destinations/${item.destinationId}`">{{ t('dashboard.fleet.openDestination') }}</RouterLink>
                </Button>
                <Button v-if="item.serverBackup" size="sm" :variant="canRun(item) || item.jobId ? 'ghost' : 'outline'" as-child>
                    <RouterLink to="/settings/server-backup">{{ t('dashboard.fleet.openServerBackup') }}</RouterLink>
                </Button>
                <Button v-if="!item.jobId && item.policy" size="sm" :variant="canRun(item) ? 'ghost' : 'outline'" as-child>
                    <RouterLink :to="`/policies/${item.policy.policy_id}`">{{ t('dashboard.fleet.openPolicy') }}</RouterLink>
                </Button>
            </div>
        </li>
    </ul>
</template>
