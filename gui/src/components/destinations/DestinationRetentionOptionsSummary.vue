<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, Scissors } from '@lucide/vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { api, apiErrorMessage } from '@/services/api'
import { formatDate } from '@/lib/format'
import { statusLabel } from '@/lib/jobUtils'
import { scheduleLabel } from '@/lib/cron'
import { RETENTION_WITHIN_FIELDS } from '@/lib/retentionOptions'
import type { Destination } from '@/types'

// The keep-by-age, keep-tag and prune settings of a destination on its
// page, with its last prune and, for an admin, "Run prune now" when it
// prunes on its own schedule.
const { t } = useI18n()

const props = defineProps<{ destination: Destination; isAdmin: boolean }>()
const emit = defineEmits<{ triggered: []; error: [message: string] }>()

const WITHIN_LABELS: Record<typeof RETENTION_WITHIN_FIELDS[number], string> = {
    retention_within: 'retentionOptions.within',
    retention_within_hourly: 'retentionOptions.withinHourly',
    retention_within_daily: 'retentionOptions.withinDaily',
    retention_within_weekly: 'retentionOptions.withinWeekly',
    retention_within_monthly: 'retentionOptions.withinMonthly',
    retention_within_yearly: 'retentionOptions.withinYearly',
}

const within = computed(() =>
    RETENTION_WITHIN_FIELDS.filter((f) => !!props.destination[f]).map((f) => ({
        field: f, label: t(WITHIN_LABELS[f]), value: props.destination[f],
    })),
)
const keepTags = computed(() => props.destination.retention_keep_tags ?? [])

const pruneLoading = ref(false)

async function triggerPrune() {
    pruneLoading.value = true
    try {
        await api(`/api/v1/destinations/${props.destination.id}/trigger-prune`, { method: 'POST' })
        emit('triggered')
    } catch (e: unknown) {
        emit('error', apiErrorMessage(e, t('retentionOptions.triggerPruneFailed')))
    } finally {
        pruneLoading.value = false
    }
}
</script>

<template>
    <div class="flex flex-col gap-2 text-sm" data-testid="retention-options-summary">
        <div v-if="within.length" class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span class="text-xs text-muted-foreground">{{ t('retentionOptions.summaryWithin') }}</span>
            <span v-for="w in within" :key="w.field" class="text-xs">
                {{ w.label }} <span class="font-mono font-medium">{{ w.value }}</span>
            </span>
        </div>
        <div v-if="keepTags.length" class="flex flex-wrap items-center gap-1">
            <span class="text-xs text-muted-foreground mr-2">{{ t('retentionOptions.summaryKeepTags') }}</span>
            <Badge v-for="tag in keepTags" :key="tag" variant="outline" class="font-mono">{{ tag }}</Badge>
        </div>
        <div class="flex flex-wrap items-center gap-2">
            <span class="text-xs text-muted-foreground">{{ t('retentionOptions.summaryPrune') }}</span>
            <span v-if="destination.prune_schedule" class="font-mono text-xs font-medium" :title="destination.prune_schedule">
                {{ scheduleLabel(destination.prune_schedule) }}
            </span>
            <span v-else class="text-xs">{{ t('retentionOptions.pruneWithRetention') }}</span>
            <span v-if="destination.prune_max_unused" class="text-xs text-muted-foreground">
                · {{ t('retentionOptions.maxUnused') }} <span class="font-mono text-foreground">{{ destination.prune_max_unused }}</span>
            </span>
            <Button v-if="isAdmin && destination.prune_schedule" variant="outline" size="sm" class="ml-auto"
                data-testid="run-prune" :disabled="pruneLoading" @click="triggerPrune">
                <Loader2 v-if="pruneLoading" class="w-4 h-4 mr-1.5 animate-spin" />
                <Scissors v-else class="w-4 h-4 mr-1.5" />
                {{ t('retentionOptions.runPruneNow') }}
            </Button>
        </div>
        <div v-if="destination.prune_schedule" class="flex items-center gap-2">
            <span class="text-xs text-muted-foreground">{{ t('retentionOptions.lastPrune') }}</span>
            <template v-if="destination.last_prune_status">
                <Badge :variant="destination.last_prune_status === 'succeeded' ? 'outline' : 'destructive'"
                    :class="destination.last_prune_status === 'succeeded' ? 'border-emerald-500/40 text-emerald-600 dark:text-emerald-400' : ''">
                    {{ statusLabel(destination.last_prune_status) }}
                </Badge>
                <span class="text-muted-foreground">{{ formatDate(destination.last_prune_at) }}</span>
                <RouterLink v-if="destination.last_prune_job_id"
                    :to="{ name: 'job-detail', params: { id: destination.last_prune_job_id } }"
                    class="text-xs underline underline-offset-4 text-muted-foreground hover:text-foreground">
                    {{ t('destinationDetail.viewJob') }}
                </RouterLink>
            </template>
            <span v-else class="text-muted-foreground">{{ t('destinationDetail.neverRun') }}</span>
        </div>
    </div>
</template>
