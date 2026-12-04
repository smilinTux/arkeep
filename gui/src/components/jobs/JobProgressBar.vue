<script setup lang="ts">
/**
 * JobProgressBar is the compact progress of a running job, for list rows,
 * the dashboard and the running jobs popover: a thin bar, the share done and
 * the time left (or, for an integrity check, the phase it is in). A backup
 * that has read everything but still uploads shows a bar without a share and
 * "Finishing" (see backupStage), never 100% while it runs, with the estimated
 * time left of the upload when the agent estimates it (an upload limit),
 * which while reading also counts the upload backlog.
 */
import { computed, type HTMLAttributes } from 'vue'
import { useI18n } from 'vue-i18n'
import { Progress } from '@/components/ui/progress'
import { checkPhaseLabel, progressPercent } from '@/lib/jobUtils'
import { backupStage, finishingUpload, readingSecondsLeft, readingUpload, runningPercent, secondsLeft, wholePercent } from '@/lib/jobProgress'
import { formatDuration } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { JobProgress } from '@/types'

const props = defineProps<{
    progress: JobProgress
    class?: HTMLAttributes['class']
}>()

const { t } = useI18n()

const finishing = computed(() => !props.progress.phase && backupStage(props.progress) === 'finishing')
// A check phase has its own share; a backup never shows 100% while it runs.
const percent = computed(() => (props.progress.phase ? progressPercent(props.progress.percent_done) : runningPercent(props.progress)))
const rounded = computed(() => wholePercent(percent.value ?? 0))
const detail = computed(() => {
    if (props.progress.phase) return checkPhaseLabel(props.progress.phase)
    const upload = finishingUpload(props.progress)
    if (upload) return t('jobProgress.timeLeftEstimateShort', { time: formatDuration(upload.secondsLeft) })
    if (readingUpload(props.progress)) {
        const est = readingSecondsLeft(props.progress)
        return est === null ? '' : t('jobProgress.timeLeftEstimateShort', { time: formatDuration(est) })
    }
    const left = secondsLeft(props.progress)
    return left === null ? '' : t('jobProgress.timeLeftShort', { time: formatDuration(left) })
})
</script>

<template>
    <div :class="cn('flex min-w-24 flex-col gap-1', props.class)" data-testid="job-progress-bar">
        <Progress :model-value="percent" class="h-1.5" indicator-class="bg-status-running-solid"
            :aria-label="finishing ? t('jobProgress.finishing') : t('jobProgress.ariaDone', { n: rounded })" />
        <div class="flex items-baseline justify-between gap-2 text-xs leading-none text-muted-foreground tabular-nums">
            <span v-if="finishing" class="font-medium text-foreground">{{ t('jobProgress.finishing') }}</span>
            <span v-else class="font-medium text-foreground">{{ t('jobProgress.percent', { n: rounded }) }}</span>
            <span v-if="detail" class="truncate">{{ detail }}</span>
        </div>
    </div>
</template>
