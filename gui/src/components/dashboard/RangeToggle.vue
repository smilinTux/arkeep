<script setup lang="ts">
/**
 * RangeToggle picks how many days the activity charts show: a segmented
 * control (a reka-ui toggle group, so arrow keys move between the options).
 * One option is always chosen: pressing the chosen one again keeps it.
 */
import { useI18n } from 'vue-i18n'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { ACTIVITY_RANGES, isActivityRange, type ActivityRange } from '@/lib/activity'

const model = defineModel<ActivityRange>({ required: true })
const { t } = useI18n()

function pick(value: unknown) {
    if (isActivityRange(value)) model.value = value
}
</script>

<template>
    <ToggleGroup type="single" :model-value="model" :aria-label="t('dashboard.activity.range')"
        class="rounded-lg bg-muted p-0.5" @update:model-value="pick">
        <ToggleGroupItem v-for="days in ACTIVITY_RANGES" :key="days" :value="days" size="sm"
            class="h-7 rounded-md px-3 text-xs text-muted-foreground hover:bg-transparent hover:text-foreground data-[state=on]:bg-background data-[state=on]:text-foreground data-[state=on]:shadow-sm motion-safe:transition-[color,background-color,box-shadow]">
            {{ t('dashboard.activity.rangeDays', { n: days }) }}
        </ToggleGroupItem>
    </ToggleGroup>
</template>
