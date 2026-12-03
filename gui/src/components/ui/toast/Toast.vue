<script setup lang="ts">
import type { ToastRootEmits, ToastRootProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import type { ToastVariants } from "."
import { reactiveOmit } from "@vueuse/core"
import { ToastRoot, useForwardPropsEmits } from "reka-ui"
import { cn } from "@/lib/utils"
import { toastVariants } from "."

const props = defineProps<ToastRootProps & {
  class?: HTMLAttributes["class"]
  variant?: ToastVariants["variant"]
}>()
const emits = defineEmits<ToastRootEmits>()

const delegatedProps = reactiveOmit(props, "class", "variant")
const forwarded = useForwardPropsEmits(delegatedProps, emits)
</script>

<template>
  <ToastRoot
    v-bind="forwarded"
    data-slot="toast"
    :data-variant="variant ?? 'default'"
    :class="cn(toastVariants({ variant }), props.class)"
  >
    <slot />
  </ToastRoot>
</template>
