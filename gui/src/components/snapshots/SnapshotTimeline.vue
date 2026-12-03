<script setup lang="ts">
/**
 * SnapshotTimeline is a compact bar chart of snapshots per day, oldest on the
 * left and today on the right. A day without a snapshot is a thin baseline,
 * so gaps in a daily schedule stand out. Screen readers get one sentence;
 * each bar has its day and count as a tooltip.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDate } from '@/lib/format'
import { timelineDay } from '@/lib/snapshotGroups'
import { cn } from '@/lib/utils'

const props = defineProps<{
    /** Snapshots per day, oldest first. */
    timeline: number[]
    /** Start of the first day. */
    from: Date
    class?: string
}>()

const { t } = useI18n()

const peak = computed(() => Math.max(1, ...props.timeline))
const total = computed(() => props.timeline.reduce((sum, n) => sum + n, 0))
const activeDays = computed(() => props.timeline.filter((n) => n > 0).length)

const bars = computed(() => props.timeline.map((n, i) => ({
    n,
    // Any snapshot gets at least a third of the height so a single one on a
    // busy timeline is still visible.
    height: n > 0 ? Math.max(34, Math.round((n / peak.value) * 100)) : 0,
    title: t('snapshotGroups.timelineDay', n, { named: { n, date: formatDate(timelineDay(props.from, i)) } }),
})))

const label = computed(() => t('snapshotGroups.timelineLabel', total.value, {
    named: { n: total.value, days: activeDays.value, period: props.timeline.length },
}))
</script>

<template>
    <span role="img" :aria-label="label" data-testid="snapshot-timeline"
        :class="cn('flex h-6 items-end gap-px', props.class)">
        <span v-for="(bar, i) in bars" :key="i" :title="bar.title"
            :class="cn('min-w-0 flex-1 rounded-[1px]',
                bar.n > 0 ? 'bg-primary/75 dark:bg-primary/85' : 'h-0.5 bg-border',
                bar.n > 0 && i === bars.length - 1 && 'bg-primary dark:bg-primary')"
            :style="bar.n > 0 ? { height: `${bar.height}%` } : undefined" />
    </span>
</template>
