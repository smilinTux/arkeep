import type { VariantProps } from "class-variance-authority"
import { cva } from "class-variance-authority"

export { default as Toast } from "./Toast.vue"
export { default as ToastAction } from "./ToastAction.vue"
export { default as ToastClose } from "./ToastClose.vue"
export { default as ToastDescription } from "./ToastDescription.vue"
export { default as ToastTitle } from "./ToastTitle.vue"
export { default as ToastViewport } from "./ToastViewport.vue"
export { ToastProvider } from "reka-ui"

export const toastVariants = cva(
  "group pointer-events-auto relative flex w-full items-start gap-3 overflow-hidden rounded-lg border bg-card p-4 pr-10 text-card-foreground shadow-lg transition-all data-[swipe=cancel]:translate-x-0 data-[swipe=end]:translate-x-[var(--reka-toast-swipe-end-x)] data-[swipe=move]:translate-x-[var(--reka-toast-swipe-move-x)] data-[swipe=move]:transition-none data-[state=open]:animate-in data-[state=closed]:animate-out data-[swipe=end]:animate-out data-[state=closed]:fade-out-80 data-[state=closed]:slide-out-to-right-full data-[state=open]:slide-in-from-bottom-full motion-reduce:animate-none",
  {
    variants: {
      variant: {
        default: "",
        success: "border-l-4 border-l-status-healthy-solid",
        warning: "border-l-4 border-l-status-warning-solid",
        destructive: "border-l-4 border-l-status-failing-solid",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  },
)

export type ToastVariants = VariantProps<typeof toastVariants>
