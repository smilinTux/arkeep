<script setup lang="ts">
import type { ToastCloseProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import { reactiveOmit } from "@vueuse/core"
import { X } from "@lucide/vue"
import { ToastClose } from "reka-ui"
import { cn } from "@/lib/utils"

const props = defineProps<ToastCloseProps & { class?: HTMLAttributes["class"]; label?: string }>()

const delegatedProps = reactiveOmit(props, "class", "label")
</script>

<template>
  <ToastClose
    v-bind="delegatedProps"
    data-slot="toast-close"
    :aria-label="label"
    :class="cn('absolute right-2 top-2 rounded-md p-1 text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring', props.class)"
  >
    <X class="size-4" aria-hidden="true" />
  </ToastClose>
</template>
