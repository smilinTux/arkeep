<script setup lang="ts">
/**
 * SpaceWindowPicker chooses the period the storage charts cover. It is a
 * group of toggle buttons, so the choice is one click and visible at once.
 */
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { SPACE_WINDOWS } from '@/lib/space'

const days = defineModel<number>({ required: true })
const { t } = useI18n()
</script>

<template>
    <div role="group" :aria-label="t('space.window')" class="inline-flex rounded-md border p-0.5">
        <Button v-for="n in SPACE_WINDOWS" :key="n" type="button" size="sm"
            :variant="days === n ? 'secondary' : 'ghost'" class="h-7 px-2.5 text-xs"
            :aria-pressed="days === n" @click="days = n">
            {{ n === 365 ? t('space.lastYear') : t('space.lastDays', { n }) }}
        </Button>
    </div>
</template>
