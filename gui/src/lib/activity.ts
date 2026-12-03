/**
 * Logic of the dashboard activity charts, kept apart from the components so
 * it is easy to test: the ranges a user can pick, the split of a fetched
 * window into the period shown and the period before it, totals, success
 * rates and the unit a byte axis is drawn in.
 *
 * The server's GET /api/v1/dashboard/activity?days=N answers N UTC days,
 * oldest first. The charts ask for twice the range they show, so the first
 * half is the previous period their headline compares against.
 */

/** Ranges the dashboard offers, in days. */
export const ACTIVITY_RANGES = [7, 14, 30] as const
export type ActivityRange = (typeof ACTIVITY_RANGES)[number]
export const DEFAULT_ACTIVITY_RANGE: ActivityRange = 7

/**
 * Mirrors dayJobActivityResponse in server/internal/api/dashboards.go.
 * partial counts the failed jobs that still succeeded on at least one
 * destination; it is part of failed.
 */
export interface DayJobActivity {
    date: string // "YYYY-MM-DD", a UTC day
    succeeded: number
    failed: number
    partial?: number
}

/** Mirrors daySizeActivityResponse in server/internal/api/dashboards.go. */
export interface DaySizeActivity {
    date: string // "YYYY-MM-DD", a UTC day
    size_bytes: number
}

/** Mirrors activityResponse in server/internal/api/dashboards.go. */
export interface ActivityResponse {
    days: number
    job_activity: DayJobActivity[]
    size_activity: DaySizeActivity[]
}

/**
 * One day of the period shown, everything a chart and its tooltip need.
 * succeeded, partial and failed do not overlap: failed counts the jobs that
 * made no copy at all.
 */
export interface ActivityDay {
    date: string
    succeeded: number
    partial: number
    failed: number
    total: number
    /** Share of the day's finished jobs that succeeded, 0 to 1; null without jobs. */
    rate: number | null
    bytes: number
}

export interface PeriodTotals {
    succeeded: number
    partial: number
    failed: number
    total: number
    /** Share of finished jobs that succeeded, 0 to 1; null when none finished. */
    rate: number | null
    bytes: number
}

export interface ActivitySummary {
    days: ActivityDay[]
    current: PeriodTotals
    /** The period of the same length just before; null when not fetched. */
    previous: PeriodTotals | null
    /** Change of the success rate against the previous period, in percentage points. */
    rateDelta: number | null
    /** Mean bytes added per day over the period shown. */
    bytesPerDay: number
}

/** True when value is one of the offered ranges (a remembered choice may be anything). */
export function isActivityRange(value: unknown): value is ActivityRange {
    return ACTIVITY_RANGES.includes(value as ActivityRange)
}

/** Success share of succeeded out of succeeded + failed, null when both are zero. */
export function successRate(succeeded: number, failed: number): number | null {
    const total = succeeded + failed
    return total > 0 ? succeeded / total : null
}

function totals(jobs: DayJobActivity[], size: DaySizeActivity[]): PeriodTotals {
    const succeeded = jobs.reduce((s, d) => s + d.succeeded, 0)
    const failed = jobs.reduce((s, d) => s + d.failed, 0)
    const partial = jobs.reduce((s, d) => s + (d.partial ?? 0), 0)
    // A partial success is not a success: the rate counts it as failed.
    return {
        succeeded,
        partial,
        failed: failed - partial,
        total: succeeded + failed,
        rate: successRate(succeeded, failed),
        bytes: size.reduce((s, d) => s + d.size_bytes, 0),
    }
}

/**
 * Summarises the last range days of an activity answer. When the answer
 * holds at least twice range days, the range days before them are the
 * previous period; otherwise previous and rateDelta are null.
 */
export function summarizeActivity(activity: ActivityResponse, range: number): ActivitySummary {
    const jobs = activity.job_activity
    const size = activity.size_activity
    const n = Math.min(range, jobs.length)
    const curJobs = jobs.slice(jobs.length - n)
    const curSize = size.slice(size.length - n)
    const bytesByDate = new Map(curSize.map((d) => [d.date, d.size_bytes]))

    const days = curJobs.map((d) => ({
        date: d.date,
        succeeded: d.succeeded,
        partial: d.partial ?? 0,
        failed: d.failed - (d.partial ?? 0),
        total: d.succeeded + d.failed,
        rate: successRate(d.succeeded, d.failed),
        bytes: bytesByDate.get(d.date) ?? 0,
    }))

    const current = totals(curJobs, curSize)
    const previous = jobs.length >= 2 * n && n > 0
        ? totals(jobs.slice(jobs.length - 2 * n, jobs.length - n), size.slice(size.length - 2 * n, size.length - n))
        : null
    const rateDelta = current.rate !== null && previous?.rate != null
        ? (current.rate - previous.rate) * 100
        : null

    return { days, current, previous, rateDelta, bytesPerDay: n > 0 ? current.bytes / n : 0 }
}

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

/**
 * The one unit (base 1024) a byte axis is drawn in, picked from its largest
 * value so small days stay visible and the ticks are round numbers of it.
 */
export function byteAxisUnit(maxBytes: number): { divisor: number; unit: string } {
    const i = maxBytes >= 1
        ? Math.min(BYTE_UNITS.length - 1, Math.floor(Math.log(maxBytes) / Math.log(1024)))
        : 0
    return { divisor: 1024 ** i, unit: BYTE_UNITS[i]! }
}

/**
 * Indexes of the days to label on an axis of count days: at most about
 * max labels, evenly spaced, always ending on the last day (today).
 */
export function axisTickIndexes(count: number, max = 7): number[] {
    if (count <= 0) return []
    const step = Math.max(1, Math.ceil(count / max))
    const ticks: number[] = []
    for (let i = count - 1; i >= 0; i -= step) ticks.unshift(i)
    return ticks
}
