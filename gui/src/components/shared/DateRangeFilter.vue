<script setup lang="ts">
/**
 * DateRangeFilter picks a range of whole days for a list filter: a button
 * that says the range ("Mar 1 to Mar 10" or "Any date"), opening a calendar
 * with one-click presets (today, the last 7, 30 or 90 days). Built on the
 * reka-ui DateRangePicker; the value is a pair of YYYY-MM-DD strings, so it
 * goes straight into the URL.
 */
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useMediaQuery } from '@vueuse/core'
import { getLocalTimeZone, parseDate, today, type DateValue } from '@internationalized/date'
import {
    DateRangePickerCalendar,
    DateRangePickerCell,
    DateRangePickerCellTrigger,
    DateRangePickerContent,
    DateRangePickerGrid,
    DateRangePickerGridBody,
    DateRangePickerGridHead,
    DateRangePickerGridRow,
    DateRangePickerHeadCell,
    DateRangePickerHeader,
    DateRangePickerHeading,
    DateRangePickerNext,
    DateRangePickerPrev,
    DateRangePickerRoot,
    DateRangePickerTrigger,
    type DateRange,
} from 'reka-ui'
import { CalendarDays, ChevronLeft, ChevronRight, X } from '@lucide/vue'
import { buttonVariants } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { DAY_RANGE_PRESETS, presetRange, type DayRange } from '@/lib/dateRange'

const props = defineProps<{
    modelValue: DayRange | null
    class?: string
}>()

const emit = defineEmits<{ 'update:modelValue': [value: DayRange | null] }>()

const { t, locale } = useI18n()
const open = ref(false)
const wide = useMediaQuery('(min-width: 640px)')
const maxValue = today(getLocalTimeZone())

// The month shown first: the picked range, else the months up to today.
const placeholder = shallowRef<DateValue>(maxValue)
watch(open, (isOpen) => {
    if (!isOpen) return
    placeholder.value = props.modelValue
        ? parseDate(props.modelValue.from)
        : wide.value ? maxValue.subtract({ months: 1 }) : maxValue
})

// The picker's value: both ends, or only a start while the user picks the end.
const value = computed<DateRange>(() => props.modelValue
    ? { start: parseDate(props.modelValue.from), end: parseDate(props.modelValue.to) }
    : { start: undefined, end: undefined })

function onPick(range: DateRange) {
    if (!range.start || !range.end) return
    emit('update:modelValue', { from: range.start.toString(), to: range.end.toString() })
    open.value = false
}

function pickPreset(days: number) {
    emit('update:modelValue', presetRange(days))
    open.value = false
}

const label = computed(() => {
    if (!props.modelValue) return t('dateRange.any')
    const tz = getLocalTimeZone()
    const start = parseDate(props.modelValue.from).toDate(tz)
    const end = parseDate(props.modelValue.to).toDate(tz)
    const fmt = new Intl.DateTimeFormat(locale.value, { month: 'short', day: 'numeric', year: start.getFullYear() === new Date().getFullYear() && end.getFullYear() === start.getFullYear() ? undefined : 'numeric' })
    return props.modelValue.from === props.modelValue.to ? fmt.format(start) : fmt.formatRange(start, end)
})

const cellClass = cn(
    buttonVariants({ variant: 'ghost' }),
    'size-9 p-0 font-normal sm:size-8',
    '[&[data-today]:not([data-selected])]:bg-accent [&[data-today]:not([data-selected])]:text-accent-foreground',
    'data-[selected]:rounded-none data-[selected]:bg-primary/15 data-[selected]:text-foreground',
    'data-[selection-start]:rounded-l-md data-[selection-start]:bg-primary data-[selection-start]:text-primary-foreground',
    'data-[selection-end]:rounded-r-md data-[selection-end]:bg-primary data-[selection-end]:text-primary-foreground',
    'data-[highlighted]:bg-primary/10 data-[disabled]:text-muted-foreground data-[disabled]:opacity-50',
    'data-[outside-view]:text-muted-foreground data-[outside-view]:opacity-60',
)
const navClass = cn(buttonVariants({ variant: 'outline' }), 'size-8 p-0 sm:size-7')

function weekKey(week: DateValue[]): string {
    return week[0]?.toString() ?? ''
}
</script>

<template>
    <div :class="cn('flex items-center', props.class)">
        <DateRangePickerRoot v-model:open="open" v-model:placeholder="placeholder" :model-value="value" :locale="locale" :max-value="maxValue"
            :number-of-months="wide ? 2 : 1" :week-starts-on="1" fixed-weeks
            @update:model-value="onPick">
            <DateRangePickerTrigger data-testid="date-range-trigger"
                :class="cn(buttonVariants({ variant: 'outline' }),
                    'h-9 min-w-0 flex-1 justify-start gap-2 px-3 font-normal',
                    props.modelValue ? 'rounded-r-none border-r-0 text-foreground' : 'text-muted-foreground')">
                <CalendarDays class="size-4 shrink-0" aria-hidden="true" />
                <span class="truncate">{{ label }}</span>
            </DateRangePickerTrigger>

            <DateRangePickerContent align="start" :side-offset="6" :collision-padding="16"
                class="z-50 max-w-[calc(100vw-2rem)] rounded-xl border bg-popover p-3 text-popover-foreground shadow-md outline-none data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0">
                <div class="flex flex-col gap-3 sm:flex-row">
                    <div class="grid grid-cols-2 gap-1 sm:flex sm:w-32 sm:flex-col" role="group" :aria-label="t('dateRange.presets')">
                        <button v-for="p in DAY_RANGE_PRESETS" :key="p.key" type="button" :data-testid="`date-preset-${p.key}`"
                            class="rounded-md px-2.5 py-1.5 text-left text-sm transition-colors outline-none hover:bg-muted focus-visible:ring-[3px] focus-visible:ring-ring/50"
                            @click="pickPreset(p.days)">
                            {{ t(`dateRange.${p.key}`) }}
                        </button>
                    </div>
                    <DateRangePickerCalendar v-slot="{ weekDays, grid }" class="sm:border-l sm:pl-3">
                        <DateRangePickerHeader class="relative flex items-center justify-between">
                            <DateRangePickerPrev :class="navClass"><ChevronLeft class="size-4" /></DateRangePickerPrev>
                            <DateRangePickerHeading class="text-sm font-medium" />
                            <DateRangePickerNext :class="navClass"><ChevronRight class="size-4" /></DateRangePickerNext>
                        </DateRangePickerHeader>
                        <div class="mt-3 flex flex-col gap-4 sm:flex-row">
                            <DateRangePickerGrid v-for="month in grid" :key="month.value.toString()" class="w-full border-collapse">
                                <DateRangePickerGridHead>
                                    <DateRangePickerGridRow class="flex">
                                        <DateRangePickerHeadCell v-for="day in weekDays" :key="day"
                                            class="w-9 text-[0.8rem] font-normal text-muted-foreground sm:w-8">
                                            {{ day }}
                                        </DateRangePickerHeadCell>
                                    </DateRangePickerGridRow>
                                </DateRangePickerGridHead>
                                <DateRangePickerGridBody>
                                    <DateRangePickerGridRow v-for="week in month.rows" :key="weekKey(week)" class="mt-1 flex">
                                        <DateRangePickerCell v-for="day in week" :key="day.toString()" :date="day" class="p-0 text-center text-sm">
                                            <DateRangePickerCellTrigger :day="day" :month="month.value" :class="cellClass" />
                                        </DateRangePickerCell>
                                    </DateRangePickerGridRow>
                                </DateRangePickerGridBody>
                            </DateRangePickerGrid>
                        </div>
                    </DateRangePickerCalendar>
                </div>
            </DateRangePickerContent>
        </DateRangePickerRoot>
        <button v-if="props.modelValue" type="button" data-testid="date-range-clear" :aria-label="t('dateRange.clear')"
            :class="cn(buttonVariants({ variant: 'outline' }), 'h-9 w-9 shrink-0 rounded-l-none p-0 text-muted-foreground hover:text-foreground')"
            @click="emit('update:modelValue', null)">
            <X class="size-4" aria-hidden="true" />
        </button>
    </div>
</template>
