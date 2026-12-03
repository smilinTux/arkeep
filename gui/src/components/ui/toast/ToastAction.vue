<script setup lang="ts">
import type { ToastActionProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import { reactiveOmit } from "@vueuse/core"
import { ToastAction } from "reka-ui"
import { cn } from "@/lib/utils"

const props = defineProps<ToastActionProps & { class?: HTMLAttributes["class"] }>()

const delegatedProps = reactiveOmit(props, "class")
</script>

<template>
  <ToastAction
    v-bind="delegatedProps"
    data-slot="toast-action"
    :class="cn('inline-flex h-8 shrink-0 items-center justify-center rounded-md border border-input-border bg-transparent px-3 text-sm font-medium transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50', props.class)"
  >
    <slot />
  </ToastAction>
</template>
