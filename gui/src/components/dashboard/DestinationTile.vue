<script setup lang="ts">
/**
 * DestinationTile is one destination of the fleet health: its status, name
 * and, for each maintenance on schedule (retention, integrity check), when
 * it last succeeded, in the stale colour when it is overdue. The tile links
 * to the destination.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import StatusDot from '@/components/shared/StatusDot.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import type { DestinationHealth, MaintenanceHealth, MaintenanceKind } from '@/lib/fleetHealth'
import type { Status } from '@/lib/status'

const props = defineProps<{ destination: DestinationHealth }>()

const { t } = useI18n()

// Literal class names so Tailwind generates them.
const ACCENT: Record<Status, string> = {
    healthy: 'bg-status-healthy-solid',
    warning: 'bg-status-warning-solid',
    failing: 'bg-status-failing-solid',
    stale: 'bg-status-stale-solid',
    running: 'bg-status-running-solid',
    idle: 'bg-border',
}

const rows = computed(() => {
    const out: { kind: MaintenanceKind; label: string; m: MaintenanceHealth }[] = []
    if (props.destination.retention) out.push({ kind: 'retention', label: t('dashboard.fleet.lastRetention'), m: props.destination.retention })
    if (props.destination.check) out.push({ kind: 'check', label: t('dashboard.fleet.lastCheck'), m: props.destination.check })
    return out
})
</script>

<template>
    <RouterLink :to="`/destinations/${destination.destination_id}`" :data-health="destination.health" data-testid="destination-tile"
        class="group relative flex min-w-0 flex-col gap-2 overflow-hidden rounded-xl border bg-card p-4 pl-5 text-card-foreground shadow-xs outline-none transition-[box-shadow,transform,border-color] duration-200 hover:-translate-y-0.5 hover:border-foreground/15 hover:shadow-md focus-visible:ring-[3px] focus-visible:ring-ring/50 motion-reduce:transition-none motion-reduce:hover:translate-y-0">
        <span class="absolute inset-y-0 left-0 w-1" :class="ACCENT[destination.health]" aria-hidden="true" />

        <div class="flex min-w-0 items-center gap-2">
            <StatusDot :status="destination.health" />
            <span class="truncate font-medium" :title="destination.name">{{ destination.name }}</span>
        </div>

        <div v-for="row in rows" :key="row.kind" class="flex min-w-0 flex-col gap-0.5" :data-overdue="row.m.overdue">
            <span class="text-xs text-muted-foreground">{{ row.label }}</span>
            <span class="text-sm font-medium tabular-nums" :class="{ 'text-status-stale': row.m.overdue }">
                <TimeAgo :value="row.m.last_success_at" :fallback="t('dashboard.fleet.never')" />
                <span v-if="row.m.overdue" class="text-xs"> ({{ t('dashboard.fleet.overdue') }})</span>
            </span>
        </div>
    </RouterLink>
</template>
