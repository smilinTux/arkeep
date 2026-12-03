/**
 * useToast: short feedback after an action ("Backup started for Photo
 * library"), shown by the Toaster in App.vue. One shared list, so any page,
 * sheet or dialog can toast, and the toast outlives the component that
 * raised it (a sheet that closes, a page that navigates away).
 */

import { ref } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { describeError, type HumaneError } from '@/lib/errors'

export type ToastVariant = 'default' | 'success' | 'warning' | 'destructive'

export interface ToastOptions {
  title: string
  description?: string
  /** Raw text behind an error, shown in a Details disclosure. */
  details?: string
  variant?: ToastVariant
  /** A follow-up: "View job". */
  action?: { label: string; to: RouteLocationRaw }
  /** Milliseconds before it closes; errors stay longer. */
  duration?: number
}

export interface ToastItem extends ToastOptions {
  id: number
  open: boolean
}

/** Toasts shown at once; older ones close. */
export const MAX_TOASTS = 3
/** How long a closed toast stays in the list for its exit animation. */
const EXIT_MS = 200
const ERROR_DURATION_MS = 10_000

const toasts = ref<ToastItem[]>([])
let nextId = 1

function dismiss(id: number) {
  const item = toasts.value.find((t) => t.id === id)
  if (!item || !item.open) return
  item.open = false
  setTimeout(() => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }, EXIT_MS)
}

function show(options: ToastOptions): number {
  const id = nextId++
  toasts.value.push({ ...options, id, open: true })
  const open = toasts.value.filter((t) => t.open)
  for (const old of open.slice(0, Math.max(0, open.length - MAX_TOASTS))) dismiss(old.id)
  return id
}

function success(title: string, options: Omit<ToastOptions, 'title' | 'variant'> = {}): number {
  return show({ ...options, title, variant: 'success' })
}

/**
 * error toasts a failed action: what failed (fallback, the title), why in
 * plain words, and the raw message as details.
 */
function error(err: unknown, fallback: string, options: Omit<ToastOptions, 'title' | 'variant'> = {}): number {
  const humane: HumaneError = describeError(err, fallback)
  const known = humane.kind !== null
  return show({
    title: fallback,
    // A known error: summary and hint. Otherwise the server's own message, if it said more than the fallback.
    description: known ? `${humane.summary} ${humane.hint ?? ''}`.trim() : humane.summary !== fallback ? humane.summary : undefined,
    details: known ? humane.details : undefined,
    duration: ERROR_DURATION_MS,
    ...options,
    variant: 'destructive',
  })
}

export const toast = Object.assign(show, { success, error, dismiss })

export function useToast() {
  return { toasts, toast }
}
