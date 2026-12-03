<script setup lang="ts">
/**
 * RetentionRuleChips shows a destination's keep rules as chips, "Daily 7",
 * "Weekly 4", leaving out the rules that keep nothing.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { retentionRules } from '@/lib/destinationHealth'
import { formatCount } from '@/lib/format'
import type { Destination } from '@/types'

const props = defineProps<{ destination: Destination }>()
const { t } = useI18n()

const LABELS = {
    last: 'destinationDetail.retentionLast',
    hourly: 'destinationDetail.retentionHourly',
    daily: 'destinationDetail.retentionDaily',
    weekly: 'destinationDetail.retentionWeekly',
    monthly: 'destinationDetail.retentionMonthly',
    yearly: 'destinationDetail.retentionYearly',
} as const

const rules = computed(() => retentionRules(props.destination))
</script>

<template>
    <ul v-if="rules.length" class="flex flex-wrap gap-1.5" :aria-label="t('destinationTabs.retention.rules')">
        <li v-for="rule in rules" :key="rule.key" data-testid="retention-rule"
            class="inline-flex items-baseline gap-1.5 rounded-md border bg-background px-2 py-1 text-xs">
            <span class="text-muted-foreground">{{ t(LABELS[rule.key]) }}</span>
            <span class="font-semibold tabular-nums text-foreground">{{ formatCount(rule.count) }}</span>
        </li>
    </ul>
    <p v-else class="text-sm text-muted-foreground">{{ t('destinationTabs.retention.keepsNothing') }}</p>
</template>
