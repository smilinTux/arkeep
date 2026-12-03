<script setup lang="ts">
/**
 * JobLogTail shows a job's log. While the job runs it follows new lines as
 * they arrive; scrolling up (or Pause) stops following so a line can be
 * read, and "Jump to latest" or Follow resumes. Copy puts the whole log on
 * the clipboard as plain text.
 */
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@vueuse/core'
import { ArrowDown, Check, Copy, Pause, Play } from '@lucide/vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { formatTime } from '@/lib/format'
import type { JobLog } from '@/types'

const props = withDefaults(defineProps<{
    logs: JobLog[]
    /** The job is running: new lines keep arriving. */
    live?: boolean
    loading?: boolean
}>(), {
    live: false,
    loading: false,
})

const { t } = useI18n()

// How close to the bottom (px) still counts as following.
const BOTTOM_SLACK = 24

const scroller = ref<HTMLElement | null>(null)
const following = ref(true)
const unseen = ref(false)

function levelVariant(level: string): 'secondary' | 'failing' | 'warning' {
    switch (level) {
        case 'error': return 'failing'
        case 'warn': return 'warning'
        default: return 'secondary'
    }
}

function scrollToEnd() {
    const el = scroller.value
    if (el) el.scrollTop = el.scrollHeight
    unseen.value = false
}

function onScroll() {
    const el = scroller.value
    if (!el || !props.live) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_SLACK
    following.value = atBottom
    if (atBottom) unseen.value = false
}

function toggleFollow() {
    following.value = !following.value
    if (following.value) scrollToEnd()
}

function jumpToLatest() {
    following.value = true
    scrollToEnd()
}

watch(() => props.logs.length, async (n, old) => {
    if (n === old) return
    if (following.value) {
        await nextTick()
        scrollToEnd()
    } else {
        unseen.value = true
    }
}, { flush: 'post' })

const text = computed(() => props.logs
    .map((l) => `${formatTime(l.timestamp, { seconds: true })} ${l.level.toUpperCase()} ${l.message}`)
    .join('\n'))
const { copy, copied, isSupported } = useClipboard({ source: text, legacy: true })
</script>

<template>
    <section aria-labelledby="job-log-title" class="flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 id="job-log-title" class="text-base font-semibold">{{ live ? t('jobLog.liveTitle') : t('jobLog.title') }}</h2>
            <div class="flex items-center gap-2">
                <Button v-if="live" variant="outline" size="sm" class="gap-1.5" :aria-pressed="!following"
                    @click="toggleFollow">
                    <component :is="following ? Pause : Play" class="size-3.5" aria-hidden="true" />
                    {{ following ? t('jobLog.pause') : t('jobLog.follow') }}
                </Button>
                <Button v-if="isSupported" variant="outline" size="sm" class="gap-1.5" :disabled="!logs.length"
                    @click="copy()">
                    <component :is="copied ? Check : Copy" class="size-3.5" aria-hidden="true" />
                    <span aria-live="polite">{{ copied ? t('jobLog.copied') : t('jobLog.copy') }}</span>
                </Button>
            </div>
        </div>

        <div v-if="loading" class="flex flex-col gap-2">
            <Skeleton v-for="n in 4" :key="n" class="h-5 w-full" />
        </div>

        <div v-else class="relative">
            <div ref="scroller" role="log" tabindex="0" :aria-label="t('jobLog.ariaLabel')"
                :aria-live="live && following ? 'polite' : 'off'"
                class="max-h-[50vh] min-h-32 overflow-y-auto rounded-lg border bg-muted/30 p-3 font-mono text-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                data-testid="job-log" @scroll.passive="onScroll">
                <ol v-if="logs.length" class="flex flex-col gap-1">
                    <li v-for="log in logs" :key="log.id" class="flex items-start gap-2">
                        <span class="shrink-0 pt-px text-muted-foreground tabular-nums">
                            {{ formatTime(log.timestamp, { seconds: true }) }}
                        </span>
                        <Badge :variant="levelVariant(log.level)" class="h-4 shrink-0 px-1 py-0 text-[10px]">
                            {{ log.level.toUpperCase() }}
                        </Badge>
                        <span class="min-w-0 wrap-anywhere leading-relaxed" :class="{
                            'text-status-failing': log.level === 'error',
                            'text-status-warning': log.level === 'warn',
                        }">{{ log.message }}</span>
                    </li>
                </ol>
                <p v-else class="py-8 text-center font-sans text-sm text-muted-foreground">
                    {{ live ? t('jobLog.waiting') : t('jobLog.empty') }}
                </p>
            </div>
            <Button v-if="live && !following && unseen" size="sm" variant="secondary"
                class="absolute right-3 bottom-3 gap-1.5 shadow-md" @click="jumpToLatest">
                <ArrowDown class="size-3.5" aria-hidden="true" />
                {{ t('jobLog.jumpToLatest') }}
            </Button>
        </div>
    </section>
</template>
