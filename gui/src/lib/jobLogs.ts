/**
 * The log of a job as the job page shows it: the lines the server stored,
 * plus the lines that arrived live over the WebSocket and are not stored
 * yet.
 *
 * The server publishes each line live as it receives it and stores the lines
 * in batches, within a few seconds. A page that opens while the job runs (from
 * the Run Now toast, say) can miss live lines: those sent before it
 * subscribed, or while the socket reopened to add the job topic. Fetching the
 * stored log again fills those in, so the page fetches it on load, every few
 * seconds while the job runs, when the socket comes back and when the job
 * ends, and merges the result with what it already shows.
 */

import type { JobLog } from '@/types'

// A live line has no stored id: it is matched to its stored copy by what it
// says and when (the live copy carries whole seconds).
function lineKey(l: Pick<JobLog, 'level' | 'message' | 'timestamp'>): string {
    const at = Date.parse(l.timestamp)
    return `${l.level}\u0000${Number.isNaN(at) ? l.timestamp : Math.floor(at / 1000)}\u0000${l.message}`
}

function time(l: JobLog): number {
    const at = Date.parse(l.timestamp)
    return Number.isNaN(at) ? Number.POSITIVE_INFINITY : at
}

/**
 * mergeJobLogs returns the stored lines and the lines of shown that the stored
 * ones do not cover, in time order. A line in both shows once; a line sent
 * twice within one second shows as often as it was sent.
 */
export function mergeJobLogs(stored: JobLog[], shown: JobLog[]): JobLog[] {
    const left = new Map<string, number>()
    for (const l of stored) {
        const k = lineKey(l)
        left.set(k, (left.get(k) ?? 0) + 1)
    }
    const storedIds = new Set(stored.map((l) => l.id))
    const extra: JobLog[] = []
    for (const l of shown) {
        if (storedIds.has(l.id)) continue
        const k = lineKey(l)
        const n = left.get(k) ?? 0
        if (n > 0) {
            left.set(k, n - 1)
            continue
        }
        extra.push(l)
    }
    if (extra.length === 0) return stored
    // Array.prototype.sort is stable: lines of the same second keep the
    // stored order, then the order they arrived in.
    return [...stored, ...extra].sort((a, b) => time(a) - time(b))
}
