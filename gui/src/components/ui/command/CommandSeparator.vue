<script setup lang="ts">
import type { HTMLAttributes } from "vue"
import { Separator } from "@/components/ui/separator"
import { cn } from "@/lib/utils"

const props = defineProps<{ class?: HTMLAttributes["class"] }>()
</script>

<template>
  <Separator data-slot="command-separator" :class="cn('-mx-1 h-px', props.class)" />
</template>
