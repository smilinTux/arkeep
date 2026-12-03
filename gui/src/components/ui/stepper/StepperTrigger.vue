<script lang="ts" setup>
import type { StepperTriggerProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import { reactiveOmit } from "@vueuse/core"
import { StepperTrigger, useForwardProps } from "reka-ui"
import { cn } from "@/lib/utils"

const props = defineProps<StepperTriggerProps & { class?: HTMLAttributes["class"] }>()

const delegatedProps = reactiveOmit(props, "class")

const forwarded = useForwardProps(delegatedProps)
</script>

<template>
  <StepperTrigger
    data-slot="stepper-trigger"
    v-bind="forwarded"
    :class="cn(
      'flex items-center gap-2 rounded-md p-1 text-left outline-none transition-colors',
      'focus-visible:ring-ring/50 focus-visible:ring-[3px]',
      'group-data-[disabled]:cursor-not-allowed',
      props.class,
    )"
  >
    <slot />
  </StepperTrigger>
</template>
