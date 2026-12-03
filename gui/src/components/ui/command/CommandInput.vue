<script setup lang="ts">
import type { ListboxFilterProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import { reactiveOmit } from "@vueuse/core"
import { Search } from "@lucide/vue"
import { ListboxFilter, useForwardProps } from "reka-ui"
import { cn } from "@/lib/utils"

defineOptions({
  inheritAttrs: false,
})

const props = defineProps<ListboxFilterProps & {
  class?: HTMLAttributes["class"]
}>()
const emits = defineEmits<{ "update:modelValue": [value: string] }>()

const delegatedProps = reactiveOmit(props, "class", "modelValue")
const forwarded = useForwardProps(delegatedProps)
</script>

<template>
  <div data-slot="command-input-wrapper" class="flex h-12 items-center gap-2 border-b px-3">
    <Search class="size-4 shrink-0 opacity-60" aria-hidden="true" />
    <ListboxFilter
      data-slot="command-input"
      v-bind="{ ...forwarded, ...$attrs }"
      :model-value="modelValue"
      :class="cn('placeholder:text-muted-foreground flex h-10 w-full rounded-md bg-transparent py-3 text-base outline-hidden disabled:cursor-not-allowed disabled:opacity-50 sm:text-sm', props.class)"
      @update:model-value="emits('update:modelValue', $event)"
    />
    <slot />
  </div>
</template>
