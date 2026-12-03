<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useField } from 'vee-validate'
import { ChevronDown, ChevronRight } from '@lucide/vue'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Field, FieldError, FieldLabel } from '@/components/ui/field'
import CronHint from '@/components/shared/CronHint.vue'
import type { RetentionWithinField } from '@/lib/retentionOptions'

// The advanced retention options of the destination form: keep by age
// (--keep-within*), keep tags (--keep-tag), and a prune on its own schedule
// with --max-unused. A field of the DestinationSheet form, which validates
// and sends them (lib/retentionOptions). Collapsed unless one is set.
const { t } = useI18n()

const props = defineProps<{
    // olderAgent: the destination's maintenance agent cannot apply these
    // options (it did not report the capability).
    olderAgent?: boolean
}>()

const WITHIN: { field: RetentionWithinField; labelKey: string; id: string }[] = [
    { field: 'retention_within', labelKey: 'retentionOptions.within', id: 'ret-within' },
    { field: 'retention_within_hourly', labelKey: 'retentionOptions.withinHourly', id: 'ret-within-hourly' },
    { field: 'retention_within_daily', labelKey: 'retentionOptions.withinDaily', id: 'ret-within-daily' },
    { field: 'retention_within_weekly', labelKey: 'retentionOptions.withinWeekly', id: 'ret-within-weekly' },
    { field: 'retention_within_monthly', labelKey: 'retentionOptions.withinMonthly', id: 'ret-within-monthly' },
    { field: 'retention_within_yearly', labelKey: 'retentionOptions.withinYearly', id: 'ret-within-yearly' },
]
// The form hides this component while retention is off. vee-validate drops
// the value of a field whose component unmounts, which would leave these
// fields undefined: turning retention off would then fail validation on
// fields nobody can see, and turning it back on would lose the stored
// options. Keep the values instead.
const keep = { keepValueOnUnmount: true }
const within = WITHIN.map((w) => ({ ...w, input: useField<string>(w.field, undefined, keep) }))
const { value: keepTags, errorMessage: keepTagsError } = useField<string>('retention_keep_tags', undefined, keep)
const { value: pruneSeparate } = useField<boolean>('prune_separate', undefined, keep)
const { value: pruneSchedule, errorMessage: pruneScheduleError } = useField<string>('prune_schedule', undefined, keep)
const { value: maxUnused, errorMessage: maxUnusedError } = useField<string>('prune_max_unused', undefined, keep)

const open = ref(
    within.some((w) => !!w.input.value.value) || !!keepTags.value || pruneSeparate.value || !!maxUnused.value || !!props.olderAgent,
)
</script>

<template>
    <div class="flex flex-col gap-3" data-testid="retention-options">
        <button type="button" class="flex items-center gap-1 self-start text-sm font-medium"
            data-testid="retention-options-toggle" :aria-expanded="open" @click="open = !open">
            <ChevronDown v-if="open" class="size-4" />
            <ChevronRight v-else class="size-4" />
            {{ t('retentionOptions.advanced') }}
        </button>

        <template v-if="open">
            <p class="text-muted-foreground text-xs -mt-2">{{ t('retentionOptions.advancedHelp') }}</p>
            <p v-if="olderAgent" class="text-xs text-destructive" data-testid="retention-options-older-agent">
                {{ t('retentionOptions.olderAgent') }}
            </p>

            <p class="text-sm font-medium">{{ t('retentionOptions.keepWithin') }}</p>
            <p class="text-muted-foreground text-xs -mt-2">{{ t('retentionOptions.keepWithinHelp') }}</p>
            <div class="grid grid-cols-2 gap-3">
                <Field v-for="w in within" :key="w.field">
                    <FieldLabel :for="w.id">{{ t(w.labelKey) }}</FieldLabel>
                    <Input :id="w.id" v-model="w.input.value.value" class="font-mono" placeholder="30d"
                        :class="w.input.errorMessage.value ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                    <FieldError v-if="w.input.errorMessage.value">{{ w.input.errorMessage.value }}</FieldError>
                </Field>
            </div>

            <Field>
                <FieldLabel for="ret-keep-tags">{{ t('retentionOptions.keepTags') }}</FieldLabel>
                <Input id="ret-keep-tags" v-model="keepTags" class="font-mono" placeholder="keep, audit"
                    :class="keepTagsError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="keepTagsError">{{ keepTagsError }}</FieldError>
                <p v-else class="text-muted-foreground text-xs">{{ t('retentionOptions.keepTagsHelp') }}</p>
            </Field>

            <div class="flex items-center justify-between gap-4">
                <div>
                    <p class="text-sm font-medium">{{ t('retentionOptions.pruneSeparate') }}</p>
                    <p class="text-muted-foreground text-xs">{{ t('retentionOptions.pruneSeparateHelp') }}</p>
                </div>
                <Switch data-testid="prune-separate" :model-value="pruneSeparate"
                    @update:model-value="pruneSeparate = $event" />
            </div>
            <Field v-if="pruneSeparate">
                <FieldLabel for="prune-schedule">{{ t('retentionOptions.pruneSchedule') }}</FieldLabel>
                <Input id="prune-schedule" v-model="pruneSchedule" class="font-mono" placeholder="0 4 * * 0"
                    :class="pruneScheduleError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="pruneScheduleError">{{ pruneScheduleError }}</FieldError>
                <CronHint v-else :expression="pruneSchedule" />
            </Field>

            <Field>
                <FieldLabel for="prune-max-unused">{{ t('retentionOptions.maxUnused') }}</FieldLabel>
                <Input id="prune-max-unused" v-model="maxUnused" class="font-mono" placeholder="5%"
                    :class="maxUnusedError ? 'border-destructive focus-visible:ring-destructive/30' : ''" />
                <FieldError v-if="maxUnusedError">{{ maxUnusedError }}</FieldError>
                <p v-else class="text-muted-foreground text-xs">{{ t('retentionOptions.maxUnusedHelp') }}</p>
            </Field>
        </template>
    </div>
</template>
