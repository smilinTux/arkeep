import type { Component } from 'vue'
import type { Status } from '@/lib/status'

/** One tab of a detail page's tab bar (PageTabsList). */
export interface PageTab {
    value: string
    label: string
    icon?: Component
    /** A number shown next to the label (snapshots, jobs). */
    count?: number | null
    /** A status worth a dot next to the label; healthy and idle are not shown. */
    status?: Status | null
    /** Accessible label of the status dot. */
    statusLabel?: string
}
