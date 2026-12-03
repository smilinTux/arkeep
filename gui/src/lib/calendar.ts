/**
 * Logic of the backup calendar (components/shared/BackupCalendar.vue): the
 * weeks-by-weekdays grid of a year of UTC days, the outcome and data level
 * of each day, its label and the summary above the grid.
 *
 * The server's GET /api/v1/dashboard/calendar?days=N answers N UTC days,
 * oldest first, the last one today (server/internal/api/dashboards.go).
 */

import { i18n } from '@/i18n'
import { formatBytes } from '@/lib/format'
import type { Status } from '@/lib/status'

/** Mirrors calendarDayResponse: partial is part of failed. */
export interface CalendarDay {
    date: string // "YYYY-MM-DD", a UTC day
    succeeded: number
    failed: number
    partial: number
    running: number
    missed: number
    bytes: number
}

/** Mirrors calendarResponse. */
export interface CalendarResponse {
    days: number
    since: string | null
    items: CalendarDay[]
}

/** The worst thing that happened on a day; running ranks above all. */
export type DayOutcome = 'running' | 'failed' | 'partial' | 'missed' | 'ok' | 'none'

/** The status colour of each outcome; none has no status. */
export const OUTCOME_STATUS: Record<DayOutcome, Status | null> = {
    running: 'running',
    failed: 'failing',
    partial: 'warning',
    missed: 'stale',
    ok: 'healthy',
    none: null,
}

/** Weeks the grid shows: a year, ending with the current week. */
export const CALENDAR_WEEKS = 53

export function dayOutcome(d: CalendarDay): DayOutcome {
    if (d.running > 0) return 'running'
    if (d.failed - d.partial > 0) return 'failed'
    if (d.partial > 0) return 'partial'
    if (d.missed > 0) return 'missed'
    if (d.succeeded > 0) return 'ok'
    return 'none'
}

/** Weekday of a "YYYY-MM-DD" date, Monday 0 to Sunday 6. */
function weekday(date: string): number {
    return (new Date(`${date}T00:00:00Z`).getUTCDay() + 6) % 7
}

/** Today as a UTC "YYYY-MM-DD" date. */
export function utcToday(now: number = Date.now()): string {
    return new Date(now).toISOString().slice(0, 10)
}

/**
 * How many days to fetch so the grid's first column starts on a Monday:
 * CALENDAR_WEEKS - 1 whole weeks and the current one up to today.
 */
export function calendarFetchDays(today: string = utcToday()): number {
    return (CALENDAR_WEEKS - 1) * 7 + weekday(today) + 1
}

export interface CalendarCell {
    /** Position in days, 0 = the first day of the grid. */
    index: number
    date: string
    day: CalendarDay
    outcome: DayOutcome
    /** The day is before the agent, policy or destination existed. */
    before: boolean
    /** Data added, 0 (none) to 4 (the most of the period). */
    level: 0 | 1 | 2 | 3 | 4
    /** Column (week) and row (weekday, Monday 0) in the grid. */
    col: number
    row: number
}

export interface CalendarGrid {
    weeks: number
    cells: CalendarCell[]
    /** Month names over the column where each month begins. */
    months: { col: number; label: string }[]
}

export function buildCalendar(items: CalendarDay[], since: string | null): CalendarGrid {
    const lead = items.length ? weekday(items[0]!.date) : 0
    const sinceDay = since ? since.slice(0, 10) : null
    const maxBytes = Math.max(0, ...items.map((d) => d.bytes))
    const monthFormat = new Intl.DateTimeFormat(i18n.global.locale.value, { month: 'short', timeZone: 'UTC' })

    const cells: CalendarCell[] = items.map((day, index) => {
        const pos = index + lead
        // A square root keeps small days visible beside the largest one.
        const level = day.bytes > 0 && maxBytes > 0
            ? Math.max(1, Math.ceil(4 * Math.sqrt(day.bytes / maxBytes))) as 1 | 2 | 3 | 4
            : 0
        const before = sinceDay !== null && day.date < sinceDay
        return {
            index,
            date: day.date,
            day,
            outcome: before ? 'none' : dayOutcome(day),
            before,
            level,
            col: Math.floor(pos / 7),
            row: pos % 7,
        }
    })

    const months: { col: number; label: string }[] = []
    for (const cell of cells) {
        if (cell.date.endsWith('-01')) {
            months.push({ col: cell.col, label: monthFormat.format(new Date(`${cell.date}T00:00:00Z`)) })
        }
    }
    // Name the month the grid opens in when its own start is out of view
    // and the next name leaves room for it.
    if (cells.length && (months[0]?.col ?? Infinity) >= 3 && !cells[0]!.date.endsWith('-01')) {
        months.unshift({ col: 0, label: monthFormat.format(new Date(`${cells[0]!.date}T00:00:00Z`)) })
    }

    return { weeks: cells.length ? cells[cells.length - 1]!.col + 1 : 0, cells, months }
}

/** "Tue, Nov 21" for a UTC date. */
export function formatCalendarDate(date: string): string {
    return new Intl.DateTimeFormat(i18n.global.locale.value, { weekday: 'short', month: 'short', day: 'numeric', timeZone: 'UTC' })
        .format(new Date(`${date}T00:00:00Z`))
}

/** What a cell says: "Tue, Nov 21: 4 succeeded, 1 failed, 1.2 GB added". */
export function cellLabel(cell: CalendarCell): string {
    const { t } = i18n.global
    const date = formatCalendarDate(cell.date)
    if (cell.before) return t('calendar.cell.before', { date })
    const d = cell.day
    const parts: string[] = []
    if (d.succeeded) parts.push(t('calendar.cell.succeeded', { n: d.succeeded }))
    if (d.partial) parts.push(t('calendar.cell.partial', { n: d.partial }))
    if (d.failed - d.partial) parts.push(t('calendar.cell.failed', { n: d.failed - d.partial }))
    if (d.running) parts.push(t('calendar.cell.running', { n: d.running }))
    if (d.missed) parts.push(t('calendar.cell.missed', d.missed, { named: { n: d.missed } }))
    if (d.bytes) parts.push(t('calendar.cell.added', { size: formatBytes(d.bytes) }))
    if (parts.length === 0) return t('calendar.cell.none', { date })
    return t('calendar.cell.label', { date, details: parts.join(', ') })
}

export interface CalendarTotals {
    /** Days with at least one backup. */
    active: number
    /** Days with a backup that saved no copy. */
    failed: number
    /** Days with a partial success (and no worse). */
    partial: number
    /** Days with a missed run and no failure. */
    missed: number
}

export function calendarTotals(cells: CalendarCell[]): CalendarTotals {
    const totals: CalendarTotals = { active: 0, failed: 0, partial: 0, missed: 0 }
    for (const c of cells) {
        if (c.before) continue
        if (c.day.succeeded + c.day.failed + c.day.running > 0) totals.active++
        if (c.outcome === 'failed') totals.failed++
        else if (c.outcome === 'partial') totals.partial++
        else if (c.outcome === 'missed') totals.missed++
    }
    return totals
}
