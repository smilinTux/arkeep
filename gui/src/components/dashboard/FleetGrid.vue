<script setup lang="ts">
/**
 * FleetGrid lays the machine tiles out worst first, in as many columns as
 * its container fits. A large fleet shows the first LIMIT tiles (the ones
 * that need attention always among them) and a button for the rest.
 */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown } from '@lucide/vue'
import { Button } from '@/components/ui/button'
import MachineTile from '@/components/dashboard/MachineTile.vue'
import { needsAttention, type MachineHealth } from '@/lib/fleetHealth'

const props = defineProps<{ machines: MachineHealth[] }>()

const { t } = useI18n()

/** Tiles shown before "Show all": three or four full rows on a wide screen. */
const LIMIT = 12

const expanded = ref(false)
const shown = computed(() => {
    if (expanded.value) return props.machines
    const attention = props.machines.filter((m) => needsAttention(m.health)).length
    return props.machines.slice(0, Math.max(LIMIT, attention))
})
const hidden = computed(() => props.machines.length - shown.value.length)
</script>

<template>
    <div class="@container flex flex-col gap-3">
        <ul class="grid grid-cols-2 gap-3 @lg:grid-cols-3 @3xl:grid-cols-4 @6xl:grid-cols-5" data-testid="fleet-grid">
            <li v-for="m in shown" :key="m.agent_id" class="min-w-0">
                <MachineTile :machine="m" class="h-full" />
            </li>
        </ul>
        <Button v-if="hidden > 0 || expanded" variant="ghost" size="sm" class="self-center text-muted-foreground"
            :aria-expanded="expanded" @click="expanded = !expanded">
            {{ expanded ? t('dashboard.fleet.showFewer') : t('dashboard.fleet.showAll', { n: machines.length }) }}
            <ChevronDown aria-hidden="true" class="transition-transform motion-reduce:transition-none" :class="{ 'rotate-180': expanded }" />
        </Button>
    </div>
</template>
