<script setup lang="ts">
/**
 * PageTabsList is the tab bar of a detail page: underlined tabs on one line
 * under the page header, each with an icon, its label and, when it has
 * something to say, a count or a status dot (a failed check on the Integrity
 * tab). On a phone the bar scrolls sideways instead of wrapping. Use it inside
 * a Tabs whose model is useTabQuery, so the open tab is in the URL.
 */
import { nextTick, onMounted, ref, watch } from 'vue'
import { TabsList, TabsTrigger } from '@/components/ui/tabs'
import StatusDot from '@/components/shared/StatusDot.vue'
import { formatCount } from '@/lib/format'
import type { Status } from '@/lib/status'
import type { PageTab } from '@/lib/pageTabs'

const props = defineProps<{
    tabs: PageTab[]
    /** Accessible name of the tab bar ("Destination sections"). */
    label: string
    /** The open tab: kept in view when the bar scrolls (a phone opened on ?tab=activity). */
    active?: string
}>()

const bar = ref<HTMLElement | null>(null)

function revealActive() {
    nextTick(() => {
        const el = bar.value?.querySelector<HTMLElement>('[role="tab"][data-state="active"]')
        el?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    })
}

onMounted(revealActive)
watch(() => props.active, revealActive)

const SHOWN: Status[] = ['failing', 'warning', 'stale', 'running']
</script>

<template>
    <div ref="bar" class="relative -mx-1 border-b">
        <TabsList :aria-label="label"
            class="h-auto w-full justify-start gap-1 overflow-x-auto rounded-none bg-transparent p-0 px-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
            <TabsTrigger v-for="tab in tabs" :key="tab.value" :value="tab.value" :data-testid="`tab-${tab.value}`"
                class="relative h-10 flex-none rounded-none border-0 bg-transparent px-3 text-muted-foreground shadow-none
                    hover:text-foreground focus-visible:ring-inset
                    data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none
                    dark:text-muted-foreground dark:data-[state=active]:border-0 dark:data-[state=active]:bg-transparent
                    after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:rounded-full after:bg-transparent
                    after:transition-colors data-[state=active]:after:bg-primary">
                <component :is="tab.icon" v-if="tab.icon" aria-hidden="true" />
                <span>{{ tab.label }}</span>
                <StatusDot v-if="tab.status && SHOWN.includes(tab.status)" :status="tab.status"
                    :label="tab.statusLabel" :pulse="false" />
                <span v-if="tab.count !== undefined && tab.count !== null"
                    class="rounded-full bg-muted px-1.5 py-px text-xs font-medium tabular-nums text-muted-foreground">
                    {{ formatCount(tab.count) }}
                </span>
            </TabsTrigger>
        </TabsList>
    </div>
</template>
