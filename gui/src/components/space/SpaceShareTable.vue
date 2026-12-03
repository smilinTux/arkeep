<script setup lang="ts">
/**
 * SpaceShareTable lists the policies of a destination, or the destinations of
 * a policy, with what each stores and a bar for its share of the total.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { formatBytes, formatCount } from '@/lib/format'
import { formatPercent } from '@/lib/space'
import type { SpaceShare } from '@/types'

const props = defineProps<{
    shares: SpaceShare[]
    kind: 'policy' | 'destination'
}>()
const { t } = useI18n()

const total = computed(() => props.shares.reduce((s, sh) => s + sh.data_added_packed, 0))
const share = (sh: SpaceShare) => (total.value > 0 ? sh.data_added_packed / total.value : 0)
const route = (sh: SpaceShare) => sh.id ? `/${props.kind === 'policy' ? 'policies' : 'destinations'}/${sh.id}` : null
</script>

<template>
    <Table>
        <TableHeader>
            <TableRow>
                <TableHead>{{ kind === 'policy' ? t('space.colPolicy') : t('space.colDestination') }}</TableHead>
                <TableHead class="text-right">{{ t('space.colSnapshots') }}</TableHead>
                <TableHead class="hidden text-right sm:table-cell">{{ t('space.colLatest') }}</TableHead>
                <TableHead class="text-right">{{ t('space.colStored') }}</TableHead>
                <TableHead class="hidden w-40 md:table-cell">{{ t('space.colShare') }}</TableHead>
            </TableRow>
        </TableHeader>
        <TableBody>
            <TableRow v-for="sh in shares" :key="sh.id || 'imported'" data-testid="space-share">
                <TableCell class="max-w-48 font-medium">
                    <RouterLink v-if="route(sh)" :to="route(sh)!" class="block truncate hover:underline underline-offset-4">
                        {{ sh.name }}
                    </RouterLink>
                    <span v-else class="block truncate text-muted-foreground italic">{{ t('space.imported') }}</span>
                </TableCell>
                <TableCell class="text-right tabular-nums">{{ formatCount(sh.snapshot_count) }}</TableCell>
                <TableCell class="hidden text-right tabular-nums sm:table-cell">{{ formatBytes(sh.latest_logical_bytes) }}</TableCell>
                <TableCell class="text-right tabular-nums">{{ formatBytes(sh.data_added_packed) }}</TableCell>
                <TableCell class="hidden md:table-cell">
                    <div class="flex items-center gap-2">
                        <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
                            <div class="h-full rounded-full bg-chart-2" :style="{ width: `${share(sh) * 100}%` }" />
                        </div>
                        <span class="w-9 text-right text-xs text-muted-foreground tabular-nums">{{ formatPercent(share(sh)) }}</span>
                    </div>
                </TableCell>
            </TableRow>
        </TableBody>
    </Table>
</template>
