<script setup lang="ts">
/**
 * RestoreProgress follows a restore job that has just started: its status,
 * how long it has run, and the last lines of its log, live from the job's
 * WebSocket topic. A restore sends no progress percentage, so the log is
 * what moves.
 */
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { CircleCheck, CircleX } from '@lucide/vue'
import StatusBadge from '@/components/shared/StatusBadge.vue'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { useNow } from '@/composables/useNow'
import { formatElapsed, formatTime } from '@/lib/format'
import { jobStatus } from '@/lib/status'
import { api } from '@/services/api'
import { useWebSocket } from '@/services/websocket'
import type { ApiResponse, Job, JobLog, JobLogPayload, JobStatus, JobStatusPayload } from '@/types'

const props = defineProps<{
    jobId: string
    agentName: string
    // target is where the files go, as the user reads it.
    target: string
}>()

const { t } = useI18n()
const now = useNow()

const TERMINAL: JobStatus[] = ['succeeded', 'failed', 'cancelled', 'interrupted']
const TAIL = 6

const status = ref<JobStatus>('pending')
const startedAt = ref<string | null>(null)
const endedAt = ref<string | null>(null)
const error = ref('')
const logs = ref<Pick<JobLog, 'level' | 'message' | 'timestamp'>[]>([])

const done = computed(() => TERMINAL.includes(status.value))
const tail = computed(() => logs.value.slice(-TAIL))

// restic's JSON lines are progress for the job page; the tail shows words.
function isResticJson(message: string): boolean {
    return message.trimStart().startsWith('{')
}

async function fetchJob() {
    try {
        const res = await api<ApiResponse<Job>>(`/api/v1/jobs/${props.jobId}`)
        // A status event may have arrived first: never step back from an end.
        if (!done.value || TERMINAL.includes(res.data.status)) status.value = res.data.status
        startedAt.value = res.data.started_at
        endedAt.value = res.data.ended_at
        error.value = res.data.error
    } catch {
        // The live events still arrive; the job page has the details.
    }
}

useWebSocket<JobLogPayload | JobStatusPayload>(`job:${props.jobId}`, (msg) => {
    if (msg.type === 'job.log' && msg.payload) {
        const p = msg.payload as JobLogPayload
        if (!isResticJson(p.message)) logs.value.push({ level: p.level, message: p.message, timestamp: p.timestamp })
    }
    if (msg.type === 'job.status' && msg.payload) {
        const p = msg.payload as JobStatusPayload
        status.value = p.status
        if (p.started_at) startedAt.value = p.started_at
        if (TERMINAL.includes(p.status)) {
            endedAt.value = p.finished_at ?? endedAt.value
            void fetchJob()
        }
    }
})

onMounted(fetchJob)
</script>

<template>
    <div class="flex flex-col gap-4" data-testid="restore-progress">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <StatusBadge :status="jobStatus(status)" :label="t(`status.${status}`)" />
            <span v-if="startedAt" class="text-sm text-muted-foreground tabular-nums">
                {{ formatElapsed(startedAt, endedAt ?? undefined, now) }}
            </span>
        </div>

        <p class="text-sm">
            {{ t('restoreSheet.progress.where', { agent: agentName, target }) }}
        </p>

        <Alert v-if="status === 'succeeded'" class="border-status-healthy/40 bg-status-healthy-soft text-status-healthy">
            <CircleCheck class="size-4" />
            <AlertTitle>{{ t('restoreSheet.progress.succeeded') }}</AlertTitle>
            <AlertDescription class="text-status-healthy">{{ t('restoreSheet.progress.succeededBody') }}</AlertDescription>
        </Alert>
        <Alert v-else-if="done" variant="destructive">
            <CircleX class="size-4" />
            <AlertTitle>{{ t(`restoreSheet.progress.ended.${status}`) }}</AlertTitle>
            <AlertDescription v-if="error">{{ error }}</AlertDescription>
        </Alert>

        <section :aria-label="t('restoreSheet.progress.logLabel')" class="rounded-md border bg-muted/40">
            <h3 class="border-b px-3 py-2 text-xs font-medium text-muted-foreground">{{ t('restoreSheet.progress.log') }}</h3>
            <ol class="flex min-h-24 flex-col gap-1 px-3 py-2 font-mono text-xs" aria-live="polite">
                <li v-if="tail.length === 0" class="text-muted-foreground">{{ t('restoreSheet.progress.waiting') }}</li>
                <li v-for="(line, i) in tail" :key="`${line.timestamp}-${i}`" class="flex gap-2"
                    :class="{ 'text-status-warning': line.level === 'warn', 'text-status-failing': line.level === 'error' }">
                    <span class="shrink-0 text-muted-foreground tabular-nums">{{ formatTime(line.timestamp, { seconds: true }) }}</span>
                    <span class="min-w-0 break-words">{{ line.message }}</span>
                </li>
            </ol>
        </section>
    </div>
</template>
