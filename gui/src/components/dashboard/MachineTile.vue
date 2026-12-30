<script setup lang="ts">
/**
 * MachineTile is one machine of the fleet grid: its status, name, a
 * 14-day sparkline of backup outcomes, its last good backup and, when it is
 * not healthy, why. The tile links to the agent.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { WifiOff } from '@lucide/vue'
import StatusDot from '@/components/shared/StatusDot.vue'
import Sparkline, { type SparkPoint } from '@/components/shared/Sparkline.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import { useNow } from '@/composables/useNow'
import { dayStatus, daysSummary, isRetrying, machineReason, type MachineHealth } from '@/lib/fleetHealth'
import { formatShortDate } from '@/lib/format'
import type { Status } from '@/lib/status'

const props = defineProps<{ machine: MachineHealth }>()

const { t, locale } = useI18n()
const now = useNow()

// Literal class names so Tailwind generates them.
const ACCENT: Record<Status, string> = {
    healthy: 'bg-status-healthy-solid',
    warning: 'bg-status-warning-solid',
    failing: 'bg-status-failing-solid',
    stale: 'bg-status-stale-solid',
    running: 'bg-status-running-solid',
    idle: 'bg-border',
}
const TEXT: Record<Status, string> = {
    healthy: 'text-status-healthy',
    warning: 'text-status-warning',
    failing: 'text-status-failing',
    stale: 'text-status-stale',
    running: 'text-status-running',
    idle: 'text-muted-foreground',
}

const points = computed<SparkPoint[]>(() => (locale.value, props.machine.days.map((d) => {
    const total = d.succeeded + d.failed
    const day = formatShortDate(d.date)
    return {
        value: total,
        status: dayStatus(d),
        label: total > 0
            ? t('dashboard.fleet.day', { day, succeeded: d.succeeded, partial: d.partial, failed: d.failed - d.partial })
            : t('dashboard.fleet.dayNone', { day }),
    }
})))
const summary = computed(() => (locale.value, daysSummary(props.machine.days)))
const reason = computed(() => (locale.value, machineReason(props.machine, now.value)))
// The reason wears the running colour while the worst policy is backed up again.
const reasonStatus = computed<Status>(() => {
    const worst = props.machine.policies.find((p) => p.enabled && p.health === props.machine.health)
    return worst && isRetrying(worst) ? 'running' : props.machine.health
})
</script>

<template>
    <RouterLink :to="`/agents/${machine.agent_id}`" :data-health="machine.health" data-testid="machine-tile"
        class="group relative flex min-w-0 flex-col gap-3 overflow-hidden rounded-xl border bg-card p-4 pl-5 text-card-foreground shadow-xs outline-none transition-[box-shadow,transform,border-color] duration-200 hover:-translate-y-0.5 hover:border-foreground/15 hover:shadow-md focus-visible:ring-[3px] focus-visible:ring-ring/50 motion-reduce:transition-none motion-reduce:hover:translate-y-0">
        <!-- Accent stripe in the status colour; the dot and the text carry it too -->
        <span class="absolute inset-y-0 left-0 w-1" :class="ACCENT[machine.health]" aria-hidden="true" />

        <div class="flex min-w-0 items-center gap-2">
            <StatusDot :status="machine.health" />
            <span class="truncate font-medium" :title="machine.name">{{ machine.name }}</span>
            <span v-if="!machine.online" class="ml-auto inline-flex shrink-0 items-center text-muted-foreground"
                :title="t('dashboard.fleet.offline')">
                <WifiOff class="size-3.5" aria-hidden="true" />
                <span class="sr-only">{{ t('dashboard.fleet.offline') }}</span>
            </span>
        </div>

        <Sparkline :points="points" :label="summary" class="h-5 w-full" />

        <div class="flex min-w-0 flex-col gap-0.5">
            <span class="text-xs text-muted-foreground">{{ t('dashboard.fleet.lastGood') }}</span>
            <span class="text-sm font-medium tabular-nums">
                <TimeAgo :value="machine.last_success_at" :fallback="t('dashboard.fleet.never')" />
            </span>
        </div>

        <p v-if="reason" class="line-clamp-2 text-xs font-medium" :class="TEXT[reasonStatus]" data-testid="machine-reason">
            {{ reason }}
        </p>
    </RouterLink>
</template>
