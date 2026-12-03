import { getLocalTimeZone, parseDate, today, type CalendarDate } from '@internationalized/date'

/** A range of whole local days, both ends included, as YYYY-MM-DD strings. */
export interface DayRange {
    from: string
    to: string
}

const DAY = /^\d{4}-\d{2}-\d{2}$/

/** parseDay reads a YYYY-MM-DD query value; anything else is undefined. */
export function parseDay(value: unknown): CalendarDate | undefined {
    if (typeof value !== 'string' || !DAY.test(value)) return undefined
    try {
        return parseDate(value)
    } catch {
        return undefined
    }
}

/**
 * dayRangeFromQuery reads ?from=&to= into a day range. A missing end is
 * the other end (one day); a reversed range is put in order.
 */
export function dayRangeFromQuery(from: unknown, to: unknown): DayRange | null {
    const start = parseDay(from)
    const end = parseDay(to)
    if (!start && !end) return null
    const a = start ?? end!
    const b = end ?? start!
    return a.compare(b) <= 0 ? { from: a.toString(), to: b.toString() } : { from: b.toString(), to: a.toString() }
}

/**
 * dayRangeToInstants turns a day range into the instants the API takes:
 * local midnight at the start of the first day, and local midnight at the
 * start of the day after the last one (exclusive).
 */
export function dayRangeToInstants(range: DayRange, timeZone = getLocalTimeZone()): { from: string; to: string } {
    const start = parseDate(range.from).toDate(timeZone)
    const end = parseDate(range.to).add({ days: 1 }).toDate(timeZone)
    return { from: start.toISOString(), to: end.toISOString() }
}

/** The ranges offered as one-click presets, ending today. */
export const DAY_RANGE_PRESETS = [
    { key: 'today', days: 1 },
    { key: 'last7', days: 7 },
    { key: 'last30', days: 30 },
    { key: 'last90', days: 90 },
] as const

/** presetRange returns the range of the last days days, today included. */
export function presetRange(days: number, timeZone = getLocalTimeZone()): DayRange {
    const end = today(timeZone)
    return { from: end.subtract({ days: days - 1 }).toString(), to: end.toString() }
}
