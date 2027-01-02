/**
 * What the GUI knows about in-app notifications: the status (severity) and
 * icon of each event type, the object it is about and where to open it, and
 * how repeats collapse. Server text (title, body) stays as sent (ADR 0029);
 * only its timestamps are shown in the reader's locale.
 *
 * Event types the server may send (server/internal/notification): an unknown
 * type still shows, as idle with a bell, so a newer server never breaks an
 * older GUI.
 */

import type { Component } from 'vue'
import {
    ArchiveX,
    Bell,
    CircleCheck,
    CircleX,
    ClockAlert,
    ClockCheck,
    TrendingDown,
    TriangleAlert,
    Wifi,
    WifiOff,
} from '@lucide/vue'
import { formatDateTime } from '@/lib/format'
import type { Status } from '@/lib/status'
import type { Notification } from '@/types'

/** The kind of object a notification is about. */
export type NotificationResource = 'job' | 'policy' | 'destination' | 'agent'

interface TypeInfo {
    status: Status
    icon: Component
    resource: NotificationResource
}

export const NOTIFICATION_TYPES: Record<string, TypeInfo> = {
    job_success: { status: 'healthy', icon: CircleCheck, resource: 'job' },
    job_failure: { status: 'failing', icon: CircleX, resource: 'job' },
    // A restore test that could not test everything (ADR 0033).
    restore_test_incomplete: { status: 'warning', icon: TriangleAlert, resource: 'job' },
    agent_offline: { status: 'warning', icon: WifiOff, resource: 'agent' },
    agent_online: { status: 'healthy', icon: Wifi, resource: 'agent' },
    // Staleness (no successful backup, retention or check within its limit).
    policy_stale: { status: 'stale', icon: ClockAlert, resource: 'policy' },
    policy_stale_resolved: { status: 'healthy', icon: ClockCheck, resource: 'policy' },
    destination_maintenance_stale: { status: 'stale', icon: ClockAlert, resource: 'destination' },
    destination_maintenance_stale_resolved: { status: 'healthy', icon: ClockCheck, resource: 'destination' },
    // A backup that looks very different from the usual ones of its policy.
    backup_unusual: { status: 'failing', icon: TriangleAlert, resource: 'policy' },
    // Snapshots or data removed outside Arkeep.
    destination_snapshots_vanished: { status: 'failing', icon: ArchiveX, resource: 'destination' },
    destination_repository_shrunk: { status: 'failing', icon: TrendingDown, resource: 'destination' },
}

/** Severities in the order they are listed: what needs action first. */
export const SEVERITY_ORDER: readonly Status[] = ['failing', 'stale', 'warning', 'healthy', 'idle']

/** The severities offered as filters (idle is only the fallback of unknown types). */
export const SEVERITY_FILTERS: readonly Status[] = ['failing', 'stale', 'warning', 'healthy']

export const RESOURCES: readonly NotificationResource[] = ['job', 'policy', 'destination', 'agent']

export type NotificationPayload = Record<string, unknown>

/** The payload of a notification as an object; the REST API sends it as JSON text. */
export function parsePayload(n: Pick<Notification, 'payload'>): NotificationPayload {
    const raw: unknown = n.payload
    if (raw && typeof raw === 'object') return raw as NotificationPayload
    if (typeof raw !== 'string' || raw === '') return {}
    try {
        const parsed: unknown = JSON.parse(raw)
        return parsed && typeof parsed === 'object' ? (parsed as NotificationPayload) : {}
    } catch {
        return {}
    }
}

function str(payload: NotificationPayload, key: string): string {
    const v = payload[key]
    // A job without a policy (retention, check) carries the zero UUID.
    return typeof v === 'string' && v !== '' && v !== '00000000-0000-0000-0000-000000000000' ? v : ''
}

/** The resource a notification is about, from its type, else from its payload. */
function resourceOf(type: string, payload: NotificationPayload): NotificationResource {
    const known = NOTIFICATION_TYPES[type]
    if (known) return known.resource
    if (str(payload, 'job_id')) return 'job'
    if (str(payload, 'policy_id')) return 'policy'
    if (str(payload, 'destination_id')) return 'destination'
    return 'agent'
}

export interface NotificationLink {
    resource: NotificationResource
    /** Object name, when the payload names it. */
    name: string
    to: string
}

/**
 * Where a notification leads: the object it is about first, then related
 * ones (a failed job also links its policy). Empty when the payload names
 * nothing that can be opened.
 */
export function notificationLinks(n: Pick<Notification, 'type' | 'payload'>): NotificationLink[] {
    const p = parsePayload(n)
    const links: NotificationLink[] = []
    const add = (resource: NotificationResource, id: string, name: string, path: string) => {
        if (id) links.push({ resource, name, to: `${path}/${id}` })
    }
    const jobId = str(p, 'job_id')
    add('job', jobId, '', '/jobs')
    add('policy', str(p, 'policy_id'), str(p, 'policy_name'), '/policies')
    // A job names its destination only for retention, check and repair runs.
    add('destination', str(p, 'destination_id'), str(p, 'destination_name'), '/destinations')
    add('agent', str(p, 'agent_id'), str(p, 'agent_name'), '/agents')
    const primary = resourceOf(n.type, p)
    return links.sort((a, b) => Number(b.resource === primary) - Number(a.resource === primary))
}

export interface NotificationView {
    status: Status
    icon: Component
    resource: NotificationResource
    /** Stable key of the object it is about, for grouping repeats. */
    objectKey: string
    /** Name of that object, when known. */
    objectName: string
    links: NotificationLink[]
}

export function describeNotification(n: Pick<Notification, 'type' | 'payload'>): NotificationView {
    const known = NOTIFICATION_TYPES[n.type]
    const payload = parsePayload(n)
    const resource = resourceOf(n.type, payload)
    const links = notificationLinks(n)
    // Repeats are about the same policy, destination or agent; a job is new
    // each time, so job events group by their policy.
    const objectId = str(payload, 'policy_id') || str(payload, 'destination_id') || str(payload, 'agent_id')
    const objectName = str(payload, 'policy_name') || str(payload, 'destination_name') || str(payload, 'agent_name')
    return {
        status: known?.status ?? 'idle',
        icon: known?.icon ?? Bell,
        resource,
        objectKey: objectId ? `${resource === 'job' ? 'policy' : resource}:${objectId}` : `${n.type}:${objectName}`,
        objectName,
        links,
    }
}

/** The event types of a severity, to filter on the server. */
export function typesOfSeverity(status: Status): string[] {
    return Object.entries(NOTIFICATION_TYPES).filter(([, v]) => v.status === status).map(([k]) => k)
}

/** The event types about a resource, to filter on the server. */
export function typesOfResource(resource: NotificationResource): string[] {
    return Object.entries(NOTIFICATION_TYPES).filter(([, v]) => v.resource === resource).map(([k]) => k)
}

/**
 * The type filter for the chosen severities and resources: the types in both
 * selections. undefined when nothing is chosen (every type, unknown ones too);
 * an empty list when the two selections share no type.
 */
export function typeFilter(severities: readonly Status[], resources: readonly NotificationResource[]): string[] | undefined {
    if (severities.length === 0 && resources.length === 0) return undefined
    return Object.entries(NOTIFICATION_TYPES)
        .filter(([, v]) => (severities.length === 0 || severities.includes(v.status))
            && (resources.length === 0 || resources.includes(v.resource)))
        .map(([k]) => k)
}

// RFC 3339 timestamps, as the server writes them into notification bodies.
const ISO_TIMESTAMP = /\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})\b/g

/** The body with its RFC 3339 timestamps written as local dates and times. */
export function humanizeBody(body: string): string {
    return body.replace(ISO_TIMESTAMP, (iso) => {
        const formatted = formatDateTime(iso)
        return formatted || iso
    })
}

export interface CollapsedNotification<T extends Notification = Notification> {
    /** The newest of the run, shown for all. */
    head: T
    /** Every notification of the run, newest first. */
    items: T[]
    unread: boolean
}

/**
 * Collapses runs of the same event about the same object ("Agent offline:
 * laptop-ana" three times in a row) into one entry with a count. Only
 * neighbours collapse, so the list stays in time order.
 */
export function collapseRepeats<T extends Notification>(items: readonly T[]): CollapsedNotification<T>[] {
    const out: CollapsedNotification<T>[] = []
    let lastKey = ''
    for (const n of items) {
        const key = `${n.type}|${describeNotification(n).objectKey}`
        const prev = out[out.length - 1]
        if (prev && key === lastKey) {
            prev.items.push(n)
            prev.unread = prev.unread || n.read_at === null
        } else {
            out.push({ head: n, items: [n], unread: n.read_at === null })
        }
        lastKey = key
    }
    return out
}

/** Start of the local day of a timestamp, for grouping by day. */
export function dayKey(iso: string): number {
    const d = new Date(iso)
    return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
}
