<script setup lang="ts">
/**
 * Toaster shows the toasts of useToast at the bottom right (bottom on
 * phones). Toasts pause while hovered or focused, close on swipe or Escape,
 * and are announced to screen readers by reka-ui's Toast.
 */
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { CircleCheck, CircleX, Info, TriangleAlert } from '@lucide/vue'
import {
    Toast,
    ToastAction,
    ToastClose,
    ToastDescription,
    ToastProvider,
    ToastTitle,
    ToastViewport,
} from '@/components/ui/toast'
import { MAX_TOASTS, useToast, type ToastVariant } from '@/composables/useToast'
import ErrorDetails from './ErrorDetails.vue'

const { t } = useI18n()
const { toasts, toast } = useToast()

const ICONS = { default: Info, success: CircleCheck, warning: TriangleAlert, destructive: CircleX }
const ICON_CLASS: Record<ToastVariant, string> = {
    default: 'text-muted-foreground',
    success: 'text-status-healthy',
    warning: 'text-status-warning',
    destructive: 'text-status-failing',
}
</script>

<template>
    <ToastProvider :label="t('toast.label')" :limit="MAX_TOASTS">
        <Toast v-for="item in toasts" :key="item.id" :open="item.open" :variant="item.variant" :duration="item.duration"
            :data-testid="`toast-${item.variant ?? 'default'}`" @update:open="(open) => { if (!open) toast.dismiss(item.id) }">
            <component :is="ICONS[item.variant ?? 'default']" class="mt-0.5 size-4 shrink-0"
                :class="ICON_CLASS[item.variant ?? 'default']" aria-hidden="true" />
            <div class="flex min-w-0 flex-1 flex-col gap-1">
                <ToastTitle>{{ item.title }}</ToastTitle>
                <ToastDescription v-if="item.description">{{ item.description }}</ToastDescription>
                <ErrorDetails v-if="item.details" :text="item.details" />
                <ToastAction v-if="item.action" :alt-text="item.action.label" as-child class="mt-1 self-start">
                    <RouterLink :to="item.action.to" @click="toast.dismiss(item.id)">{{ item.action.label }}</RouterLink>
                </ToastAction>
            </div>
            <ToastClose :label="t('toast.close')" />
        </Toast>
        <ToastViewport :label="(hotkey: string) => t('toast.region', { hotkey })" />
    </ToastProvider>
</template>
