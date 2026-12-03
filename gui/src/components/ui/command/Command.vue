<script setup lang="ts">
// Command is the shadcn-vue command menu, built on the reka-ui Listbox so it
// needs no extra package. Unlike upstream shadcn-vue it does not filter its
// items itself: the caller ranks them (src/lib/commandSearch.ts) and renders
// only the matches, which keeps the order meaningful across groups.
import type { ListboxRootEmits, ListboxRootProps } from "reka-ui"
import type { HTMLAttributes } from "vue"
import { ref } from "vue"
import { reactiveOmit } from "@vueuse/core"
import { ListboxRoot, useForwardPropsEmits } from "reka-ui"
import { cn } from "@/lib/utils"

const props = withDefaults(defineProps<ListboxRootProps & { class?: HTMLAttributes["class"] }>(), {
  highlightOnHover: true,
})
const emits = defineEmits<ListboxRootEmits>()

const delegatedProps = reactiveOmit(props, "class")
const forwarded = useForwardPropsEmits(delegatedProps, emits)

const root = ref<{ highlightFirstItem: () => void } | null>(null)

defineExpose({
  /** Highlights the first item, so Enter picks it at once. */
  highlightFirstItem: () => root.value?.highlightFirstItem(),
})
</script>

<template>
  <ListboxRoot
    ref="root"
    data-slot="command"
    v-bind="forwarded"
    :class="cn('bg-popover text-popover-foreground flex h-full w-full flex-col overflow-hidden rounded-md', props.class)"
  >
    <slot />
  </ListboxRoot>
</template>
