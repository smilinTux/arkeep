<script setup lang="ts">
/**
 * FleetHealth is the top of the dashboard: one sentence on whether every
 * machine is backed up, what needs attention with the action that helps,
 * a tile per machine, worst first, with its last good backup and a 14-day
 * sparkline, and a tile per destination with retention or an integrity
 * check on schedule. It loads GET /api/v1/dashboard/health itself.
 *
 * refresh() is called on load, by the page's refresh button and on live
 * changes; a quiet refresh keeps what is shown when it fails.
 */
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertCircle, Server } from '@lucide/vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import AttentionList from '@/components/dashboard/AttentionList.vue'
import DestinationTile from '@/components/dashboard/DestinationTile.vue'
import FleetGrid from '@/components/dashboard/FleetGrid.vue'
import TimeAgo from '@/components/shared/TimeAgo.vue'
import type { FetchOptions } from '@/composables/useLiveRefresh'
import { useNow } from '@/composables/useNow'
import { attentionItems, fleetHeadline, summarizeFleet, type FleetHealthResponse } from '@/lib/fleetHealth'
import { requestOrder } from '@/lib/requestOrder'
import { statusIcon, type Status } from '@/lib/status'
import { api } from '@/services/api'
import type { ApiResponse } from '@/types'

const { t, locale } = useI18n()
const now = useNow()

const health = ref<FleetHealthResponse | null>(null)
const loading = ref(true)
const error = ref(false)

const beginRequest = requestOrder()

async function refresh({ quiet = false }: FetchOptions = {}) {
    const request = beginRequest()
    if (!quiet && !health.value) loading.value = true
    try {
        const res = await api<ApiResponse<FleetHealthResponse>>('/api/v1/dashboard/health')
        if (!request.show()) return
        health.value = res.data
        error.value = false
    } catch {
        if (request.stale) return
        if (!quiet || !health.value) error.value = true
    } finally {
        if (!request.stale) loading.value = false
    }
}

onMounted(() => refresh())
defineExpose({ refresh })

const machines = computed(() => health.value?.machines ?? [])
const summary = computed(() => summarizeFleet(machines.value, now.value))
const headline = computed(() => (locale.value, fleetHeadline(summary.value)))
const destinations = computed(() => health.value?.destinations ?? [])
const items = computed(() => (locale.value, attentionItems(machines.value, now.value, destinations.value, health.value?.server_backup ?? null)))

const SOFT: Record<Status, string> = {
    healthy: 'bg-status-healthy-soft text-status-healthy',
    warning: 'bg-status-warning-soft text-status-warning',
    failing: 'bg-status-failing-soft text-status-failing',
    stale: 'bg-status-stale-soft text-status-stale',
    running: 'bg-status-running-soft text-status-running',
    idle: 'bg-muted text-muted-foreground',
}
</script>

<template>
    <section aria-labelledby="fleet-headline" class="flex flex-col gap-4" data-testid="fleet-health">

        <!-- Loading: the shape of the headline and a row of tiles -->
        <template v-if="loading">
            <div class="flex items-center gap-3">
                <Skeleton class="size-11 rounded-full" />
                <div class="flex flex-col gap-2">
                    <Skeleton class="h-6 w-64 max-w-[60vw]" />
                    <Skeleton class="h-4 w-44" />
                </div>
            </div>
            <div class="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
                <Skeleton v-for="n in 5" :key="n" class="h-36 rounded-xl" :class="{ 'hidden md:block': n > 2 && n < 4, 'hidden xl:block': n > 3 }" />
            </div>
            <h2 id="fleet-headline" class="sr-only">{{ t('dashboard.fleet.loading') }}</h2>
        </template>

        <Alert v-else-if="error" variant="destructive">
            <AlertCircle class="size-4" />
            <AlertDescription class="flex flex-wrap items-center gap-x-3">
                <h2 id="fleet-headline">{{ t('dashboard.fleet.loadFailed') }}</h2>
                <Button variant="link" size="sm" class="h-auto p-0 text-destructive underline" @click="refresh()">
                    {{ t('dashboard.fleet.retry') }}
                </Button>
            </AlertDescription>
        </Alert>

        <template v-else>
            <!-- Headline -->
            <div class="flex items-start gap-3 sm:items-center">
                <span class="grid size-11 shrink-0 place-items-center rounded-full transition-colors duration-500"
                    :class="SOFT[summary.status]" aria-hidden="true">
                    <component :is="summary.total === 0 ? Server : statusIcon(summary.status)" class="size-5" />
                </span>
                <div class="min-w-0">
                    <h2 id="fleet-headline" class="text-lg font-semibold tracking-tight text-balance sm:text-xl"
                        :data-status="summary.status" data-testid="fleet-headline">{{ headline }}</h2>
                    <p class="mt-0.5 text-sm text-muted-foreground">
                        <template v-if="summary.total === 0">
                            {{ t('dashboard.fleet.emptyDetail') }}
                            <RouterLink to="/agents" class="font-medium text-primary-text underline-offset-4 hover:underline">{{ t('dashboard.fleet.goToAgents') }}</RouterLink>
                        </template>
                        <template v-else>
                            <span v-if="summary.lastSuccessAt">
                                {{ t('dashboard.fleet.lastGoodFleet') }}
                                <TimeAgo :value="summary.lastSuccessAt" class="font-medium text-foreground" />
                            </span>
                            <span v-else>{{ t('dashboard.fleet.noGoodYet') }}</span>
                            <template v-if="summary.running > 0">
                                <span aria-hidden="true" class="mx-1.5">·</span>
                                <span class="text-status-running">{{ t('dashboard.fleet.backingUp', summary.running) }}</span>
                            </template>
                        </template>
                    </p>
                </div>
            </div>

            <div v-if="machines.length" class="grid items-start gap-4"
                :class="{ 'lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]': items.length }">
                <!-- Needs attention -->
                <div v-if="items.length" class="overflow-hidden rounded-xl border bg-card shadow-xs">
                    <h3 class="flex items-center gap-2 border-b px-4 py-3 text-sm font-medium">
                        {{ t('dashboard.fleet.attentionTitle') }}
                        <span class="rounded-full bg-muted px-2 py-0.5 text-xs tabular-nums text-muted-foreground">{{ items.length }}</span>
                    </h3>
                    <AttentionList :items="items" @changed="refresh({ quiet: true })" />
                </div>

                <!-- Machines -->
                <div class="flex min-w-0 flex-col gap-3">
                    <h3 class="text-xs font-medium uppercase tracking-wider text-muted-foreground">
                        {{ t('dashboard.fleet.machines', { n: machines.length }) }}
                    </h3>
                    <FleetGrid :machines="machines" />

                    <!-- Destinations: their retention and integrity checks -->
                    <template v-if="destinations.length">
                        <h3 class="mt-1 text-xs font-medium uppercase tracking-wider text-muted-foreground">
                            {{ t('dashboard.fleet.destinations', { n: destinations.length }) }}
                        </h3>
                        <ul class="@container grid grid-cols-2 gap-3 @lg:grid-cols-3 @3xl:grid-cols-4 @6xl:grid-cols-5" data-testid="destination-grid">
                            <li v-for="d in destinations" :key="d.destination_id" class="min-w-0">
                                <DestinationTile :destination="d" class="h-full" />
                            </li>
                        </ul>
                    </template>
                </div>
            </div>
        </template>
    </section>
</template>
