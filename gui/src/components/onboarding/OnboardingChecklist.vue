<script setup lang="ts">
/**
 * The getting-started checklist on the dashboard, for admins: add an agent, a
 * destination and a policy, run the first backup, test a restore. Steps tick
 * from what the server holds and follow live changes; the forms open filled
 * in with what the earlier steps made. It shows until every step is done, or
 * until the admin hides it (the command palette shows it again). A server
 * that is already set up never shows it.
 */
import { computed, defineAsyncComponent, ref, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import {
    ArchiveRestore,
    Check,
    HardDrive,
    LoaderCircle,
    PartyPopper,
    Play,
    Rocket,
    Server,
    Shield,
    X,
} from '@lucide/vue'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { useAddAgent } from '@/composables/useAddAgent'
import { useLiveRefresh } from '@/composables/useLiveRefresh'
import { onboardingProgress, useOnboardingDismissal, type OnboardingCounts, type OnboardingStepId } from '@/lib/onboarding'
import { requestOrder } from '@/lib/requestOrder'
import { cn } from '@/lib/utils'
import { api, apiErrorMessage } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import type { Agent, ApiResponse, Destination, Job, PaginatedResponse, Policy, Snapshot, TriggerResponse } from '@/types'

// The forms load only when a step opens them.
const PolicySheet = defineAsyncComponent(() => import('@/components/policies/PolicySheet.vue'))
const DestinationSheet = defineAsyncComponent(() => import('@/components/destinations/DestinationSheet.vue'))
const RestoreSheet = defineAsyncComponent(() => import('@/components/snapshots/RestoreSheet.vue'))

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const { dismissed, dismiss } = useOnboardingDismissal()
const { openAddAgent } = useAddAgent()

const ICONS: Record<OnboardingStepId, Component> = {
    agent: Server,
    destination: HardDrive,
    policy: Shield,
    backup: Play,
    restore: ArchiveRestore,
}

// ---------------------------------------------------------------------------
// What the server holds
// ---------------------------------------------------------------------------

const counts = ref<OnboardingCounts | null>(null)
// The first of each, to fill the forms of the later steps.
const firstAgent = ref<Agent | null>(null)
const firstDestination = ref<Destination | null>(null)
const firstPolicy = ref<Policy | null>(null)
// The latest backup job: a backup started from the checklist shows running.
const lastBackup = ref<Job | null>(null)
// Set when the first load found everything done: then nothing shows, unless
// the admin asks for the checklist again (from the command palette).
const doneBeforehand = ref(false)
let askedFor = false

const beginRequest = requestOrder()

function list<T>(path: string) {
    return api<ApiResponse<PaginatedResponse<T>>>(path).then((r) => r.data)
}

async function load() {
    const request = beginRequest()
    try {
        const [agents, destinations, policies, backups, restores, latestBackup] = await Promise.all([
            list<Agent>('/api/v1/agents?limit=1'),
            list<Destination>('/api/v1/destinations?limit=1'),
            list<Policy>('/api/v1/policies?limit=1'),
            list<Job>('/api/v1/jobs?type=backup&status=succeeded&limit=1'),
            list<Job>('/api/v1/jobs?type=restore&status=succeeded&limit=1'),
            list<Job>('/api/v1/jobs?type=backup&limit=1'),
        ])
        if (!request.show()) return
        const next: OnboardingCounts = {
            agent: agents.total,
            destination: destinations.total,
            policy: policies.total,
            backup: backups.total,
            restore: restores.total,
        }
        if (counts.value === null && !askedFor && onboardingProgress(next).complete) doneBeforehand.value = true
        counts.value = next
        firstAgent.value = agents.items[0] ?? null
        firstDestination.value = destinations.items[0] ?? null
        firstPolicy.value = policies.items[0] ?? null
        lastBackup.value = latestBackup.items[0] ?? null
    } catch {
        // The checklist is a guide, not a status: when it cannot load, it
        // stays out of the way (the dashboard shows the server's errors).
    }
}

// Only admins can do the steps; nothing is fetched for anyone else.
if (auth.isAdmin && !dismissed.value) {
    void load()
}
if (auth.isAdmin) {
    useLiveRefresh(['agents', 'destinations', 'policies', 'jobs'], () => (dismissed.value ? undefined : load()))
}

// Shown again after being hidden: load what changed meanwhile.
watch(dismissed, (hidden) => {
    if (hidden || !auth.isAdmin) return
    askedFor = true
    doneBeforehand.value = false
    void load()
})

const progress = computed(() => (counts.value ? onboardingProgress(counts.value) : null))
const visible = computed(() => auth.isAdmin && !dismissed.value && progress.value !== null && !doneBeforehand.value)
const percent = computed(() => (progress.value ? Math.round((progress.value.done / progress.value.total) * 100) : 0))

const backupInFlight = computed(() => {
    const s = lastBackup.value?.status
    return s === 'pending' || s === 'waiting' || s === 'running'
})
const backupFailed = computed(() => counts.value?.backup === 0 && lastBackup.value?.status === 'failed')

/** Why a step cannot be done yet, or '' when it can. */
function blockedReason(id: OnboardingStepId): string {
    const c = counts.value
    if (!c) return ''
    if (id === 'policy' && (c.agent === 0 || c.destination === 0)) return t('onboarding.steps.policy.blocked')
    if (id === 'backup' && c.policy === 0) return t('onboarding.steps.backup.blocked')
    if (id === 'restore' && c.backup === 0) return t('onboarding.steps.restore.blocked')
    return ''
}

// ---------------------------------------------------------------------------
// Actions
// ---------------------------------------------------------------------------

const busy = ref<OnboardingStepId | null>(null)
const actionError = ref('')

const policyOpen = ref(false)
const destinationOpen = ref(false)
const restoreOpen = ref(false)
const restoreSnapshot = ref<Snapshot | null>(null)
const restoreSheet = ref<unknown>(null)
// A sheet stays mounted once opened, so it can animate closed.
const used = ref<Set<'policy' | 'destination'>>(new Set())

const policyDefaults = computed(() => ({
    name: firstAgent.value ? t('onboarding.policyName', { agent: firstAgent.value.name }) : '',
    agent: firstAgent.value ? { id: firstAgent.value.id, name: firstAgent.value.name } : null,
    destinationIds: firstDestination.value ? [firstDestination.value.id] : [],
}))

const destinationDefaults = computed(() => ({
    name: t('onboarding.destinationName'),
    local_path: t('onboarding.destinationPath'),
    agent: firstAgent.value ? { id: firstAgent.value.id, name: firstAgent.value.name } : null,
}))

async function runFirstBackup() {
    if (!firstPolicy.value) return
    busy.value = 'backup'
    actionError.value = ''
    try {
        const res = await api<ApiResponse<TriggerResponse>>(`/api/v1/policies/${firstPolicy.value.id}/trigger`, { method: 'POST' })
        router.push(`/jobs/${res.data.job_id}`)
    } catch (e) {
        actionError.value = apiErrorMessage(e, t('onboarding.triggerFailed'))
    } finally {
        busy.value = null
    }
}

async function openRestore() {
    busy.value = 'restore'
    actionError.value = ''
    try {
        const snapshots = await list<Snapshot>('/api/v1/snapshots?limit=1')
        const latest = snapshots.items[0]
        if (!latest) throw new Error('no snapshot')
        restoreSnapshot.value = latest
        // The sheet fills its form (the snapshot's agent) when open turns
        // true, so it opens only once it has loaded and mounted closed.
        if (!restoreSheet.value) {
            await new Promise<void>((resolve) => {
                const stop = watch(restoreSheet, (sheet) => {
                    if (sheet) { stop(); resolve() }
                })
            })
        }
        restoreOpen.value = true
    } catch (e) {
        actionError.value = apiErrorMessage(e, t('onboarding.snapshotFailed'))
    } finally {
        busy.value = null
    }
}

function act(id: OnboardingStepId) {
    actionError.value = ''
    switch (id) {
        case 'agent':
            openAddAgent()
            break
        case 'destination':
            used.value.add('destination')
            destinationOpen.value = true
            break
        case 'policy':
            used.value.add('policy')
            policyOpen.value = true
            break
        case 'backup':
            void runFirstBackup()
            break
        case 'restore':
            void openRestore()
            break
    }
}

function onSaved() {
    void load()
}
</script>

<template>
    <section v-if="visible && progress" aria-labelledby="onboarding-title" data-testid="onboarding"
        class="relative overflow-hidden rounded-xl border bg-card text-card-foreground shadow-xs motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-top-2 motion-safe:duration-300">
        <!-- A faint wash of the brand colour behind the header. -->
        <div class="pointer-events-none absolute inset-x-0 top-0 h-32 bg-gradient-to-b from-primary/[0.07] to-transparent dark:from-primary/[0.12]"
            aria-hidden="true" />

        <div class="relative flex flex-col gap-5 p-4 sm:p-6">
            <!-- Header -->
            <div class="flex items-start gap-3 sm:gap-4">
                <span class="flex size-10 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary-text ring-1 ring-primary/15">
                    <component :is="progress.complete ? PartyPopper : Rocket" class="size-5" aria-hidden="true" />
                </span>
                <div class="min-w-0 flex-1">
                    <h2 id="onboarding-title" class="text-base font-semibold tracking-tight">
                        {{ progress.complete ? t('onboarding.complete.title') : t('onboarding.title') }}
                    </h2>
                    <p class="mt-0.5 text-sm text-muted-foreground">
                        {{ progress.complete ? t('onboarding.complete.body') : t('onboarding.subtitle') }}
                    </p>
                </div>
                <div class="hidden shrink-0 flex-col items-end gap-1.5 sm:flex">
                    <span class="text-xs font-medium text-muted-foreground tabular-nums" data-testid="onboarding-progress">
                        {{ t('onboarding.progress', { done: progress.done, total: progress.total }) }}
                    </span>
                    <Progress :model-value="percent" class="h-1.5 w-36 bg-primary/15" :aria-label="t('onboarding.progressLabel')" />
                </div>
                <Button variant="ghost" size="icon" class="-mt-1 -mr-1 size-8 shrink-0 text-muted-foreground sm:-mr-2"
                    :aria-label="t('onboarding.dismiss')" :title="t('onboarding.dismiss')" data-testid="onboarding-dismiss"
                    @click="dismiss">
                    <X class="size-4" aria-hidden="true" />
                </Button>
            </div>

            <!-- Progress on phones, under the header. -->
            <div class="flex items-center gap-3 sm:hidden">
                <Progress :model-value="percent" class="h-1.5 flex-1 bg-primary/15" :aria-label="t('onboarding.progressLabel')" />
                <span class="text-xs font-medium text-muted-foreground tabular-nums">
                    {{ t('onboarding.progress', { done: progress.done, total: progress.total }) }}
                </span>
            </div>

            <!-- Steps -->
            <ol v-if="!progress.complete" class="grid gap-2.5 lg:grid-cols-5 lg:gap-3">
                <li v-for="step in progress.steps" :key="step.id" :data-testid="`onboarding-step-${step.id}`"
                    :data-done="step.done || undefined" :data-current="step.current || undefined"
                    :aria-current="step.current ? 'step' : undefined"
                    :class="cn('flex flex-col gap-2.5 rounded-lg border p-3.5 transition-colors duration-300 sm:p-4',
                        step.done && 'border-transparent bg-muted/50',
                        step.current && 'border-primary/40 bg-primary/[0.04] shadow-xs ring-1 ring-primary/15 dark:bg-primary/[0.08]',
                        !step.done && !step.current && 'bg-background/60')">
                    <div class="flex items-center gap-2.5">
                        <span :class="cn('flex size-7 shrink-0 items-center justify-center rounded-full text-xs font-semibold tabular-nums transition-colors duration-300',
                            step.done ? 'bg-status-healthy-soft text-status-healthy'
                                : step.current ? 'bg-primary text-primary-foreground' : 'border bg-background text-muted-foreground')">
                            <Check v-if="step.done" class="size-4 motion-safe:animate-in motion-safe:zoom-in-50" aria-hidden="true" />
                            <span v-else aria-hidden="true">{{ step.number }}</span>
                        </span>
                        <h3 :class="cn('min-w-0 flex-1 text-sm font-medium leading-snug', step.done && 'text-muted-foreground')">
                            <span class="sr-only">{{ t('onboarding.stepLabel', { n: step.number }) }}: </span>
                            {{ t(`onboarding.steps.${step.id}.title`) }}
                            <span v-if="step.done" class="sr-only">({{ t('onboarding.done') }})</span>
                        </h3>
                        <component :is="ICONS[step.id]" class="size-4 shrink-0 text-muted-foreground/70" aria-hidden="true" />
                    </div>

                    <p :class="cn('text-xs leading-relaxed text-muted-foreground', step.done && 'hidden lg:block')">
                        {{ t(`onboarding.steps.${step.id}.body`) }}
                    </p>

                    <div class="mt-auto pt-0.5">
                        <!-- Done -->
                        <p v-if="step.done" class="flex items-center gap-1.5 text-xs font-medium text-status-healthy max-lg:hidden">
                            <Check class="size-3.5" aria-hidden="true" />{{ t('onboarding.done') }}
                        </p>
                        <!-- The first backup is on its way, or failed: lead to it. -->
                        <div v-else-if="step.id === 'backup' && (backupInFlight || backupFailed)"
                            class="flex flex-wrap items-center gap-x-3 gap-y-2">
                            <span :class="cn('inline-flex items-center gap-1.5 text-xs font-medium',
                                backupInFlight ? 'text-status-running' : 'text-status-failing')" data-testid="onboarding-backup-state">
                                <LoaderCircle v-if="backupInFlight" class="size-3.5 motion-safe:animate-spin" aria-hidden="true" />
                                {{ backupInFlight ? t('onboarding.steps.backup.running') : t('onboarding.steps.backup.failed') }}
                            </span>
                            <RouterLink :to="`/jobs/${lastBackup!.id}`"
                                class="rounded-sm text-xs font-medium text-primary-text underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
                                {{ t('onboarding.steps.backup.viewJob') }}
                            </RouterLink>
                            <Button v-if="backupFailed" size="sm" variant="outline" class="h-8" :disabled="busy !== null"
                                @click="act('backup')">
                                {{ t('onboarding.steps.backup.again') }}
                            </Button>
                        </div>
                        <!-- Waiting for an earlier step -->
                        <p v-else-if="blockedReason(step.id)" class="text-xs italic text-muted-foreground/80">
                            {{ blockedReason(step.id) }}
                        </p>
                        <Button v-else size="sm" :variant="step.current ? 'default' : 'outline'" class="h-8 w-full sm:w-auto lg:w-full"
                            :disabled="busy !== null" :data-testid="`onboarding-action-${step.id}`" @click="act(step.id)">
                            <LoaderCircle v-if="busy === step.id" class="size-3.5 motion-safe:animate-spin" aria-hidden="true" />
                            {{ t(`onboarding.steps.${step.id}.action`) }}
                        </Button>
                    </div>
                </li>
            </ol>

            <p v-if="actionError" role="alert" class="text-sm text-destructive">{{ actionError }}</p>

            <!-- Everything done while the admin watched: one last word, then hide. -->
            <div v-if="progress.complete" class="flex justify-end">
                <Button size="sm" variant="outline" data-testid="onboarding-finish" @click="dismiss">
                    {{ t('onboarding.complete.hide') }}
                </Button>
            </div>
        </div>

        <DestinationSheet v-if="used.has('destination')" :open="destinationOpen" :destination="null" :defaults="destinationDefaults"
            @update:open="destinationOpen = $event" @saved="onSaved" />
        <PolicySheet v-if="used.has('policy')" :open="policyOpen" :policy="null" :defaults="policyDefaults"
            @update:open="policyOpen = $event" @saved="onSaved" />
        <RestoreSheet v-if="restoreSnapshot" ref="restoreSheet" :open="restoreOpen" :snapshot="restoreSnapshot"
            @update:open="restoreOpen = $event" />
    </section>
</template>
