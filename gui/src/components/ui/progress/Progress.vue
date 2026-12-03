<script setup lang="ts">
import type { ProgressRootProps } from 'reka-ui'
import { ProgressIndicator, ProgressRoot } from 'reka-ui'
import { reactiveOmit } from '@vueuse/core'
import { cn } from '@/lib/utils'

// A null modelValue is an indeterminate bar: work goes on, but how much is
// left is unknown. It shows full and pulsing instead of a share.
const props = withDefaults(
    defineProps<ProgressRootProps & { class?: string; indicatorClass?: string }>(),
    { modelValue: 0 },
)

const delegatedProps = reactiveOmit(props, 'class', 'indicatorClass')
</script>

<template>
    <ProgressRoot
        data-slot="progress"
        :class="cn('relative h-2 w-full overflow-hidden rounded-full bg-secondary', props.class)"
        v-bind="delegatedProps"
    >
        <ProgressIndicator
            :class="cn('h-full w-full flex-1 bg-primary motion-safe:transition-all motion-safe:duration-300', props.indicatorClass,
                props.modelValue === null && 'opacity-60 motion-safe:animate-pulse')"
            :style="{ transform: `translateX(-${props.modelValue === null ? 0 : 100 - (props.modelValue ?? 0)}%)` }"
        />
    </ProgressRoot>
</template>
