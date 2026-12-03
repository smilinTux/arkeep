<script setup lang="ts">
/**
 * JobProgressBar is the compact progress of a running job, for list rows,
 * the dashboard and the running jobs popover: a thin bar, the share done and
 * the time left (or, for an integrity check, the phase it is in).
 */
import { computed, type HTMLAttributes } from 'vue'
import { useI18n } from 'vue-i18n'
import { Progress } from '@/components/ui/progress'
import { checkPhaseLabel, progressPercent } from '@/lib/jobUtils'
import { secondsLeft, wholePercent } from '@/lib/jobProgress'
import { formatDuration } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { JobProgress } from '@/types'

const props = defineProps<{
    progress: JobProgress
    class?: HTMLAttributes['class']
}>()

const { t } = useI18n()

const percent = computed(() => progressPercent(props.progress.percent_done))
const rounded = computed(() => wholePercent(percent.value))
const detail = computed(() => {
    if (props.progress.phase) return checkPhaseLabel(props.progress.phase)
    const left = secondsLeft(props.progress)
    return left === null ? '' : t('jobProgress.timeLeftShort', { time: formatDuration(left) })
})
</script>

<template>
    <div :class="cn('flex min-w-24 flex-col gap-1', props.class)" data-testid="job-progress-bar">
        <Progress :model-value="percent" class="h-1.5" indicator-class="bg-status-running-solid"
            :aria-label="t('jobProgress.ariaDone', { n: rounded })" />
        <div class="flex items-baseline justify-between gap-2 text-xs leading-none text-muted-foreground tabular-nums">
            <span class="font-medium text-foreground">{{ t('jobProgress.percent', { n: rounded }) }}</span>
            <span v-if="detail" class="truncate">{{ detail }}</span>
        </div>
    </div>
</template>
