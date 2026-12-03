import { afterEach, describe, expect, it } from 'vitest'
import { i18n } from '@/i18n'
import {
  buildCalendar,
  calendarFetchDays,
  calendarTotals,
  cellLabel,
  dayOutcome,
  formatCalendarDate,
  type CalendarDay,
} from './calendar'

afterEach(() => {
  i18n.global.locale.value = 'en'
})

function day(date: string, over: Partial<CalendarDay> = {}): CalendarDay {
  return { date, succeeded: 0, failed: 0, partial: 0, running: 0, missed: 0, bytes: 0, ...over }
}

// days builds n consecutive UTC days from start, each shaped by f.
function days(start: string, n: number, f: (i: number) => Partial<CalendarDay> = () => ({})): CalendarDay[] {
  const t0 = Date.parse(`${start}T00:00:00Z`)
  return Array.from({ length: n }, (_, i) => day(new Date(t0 + i * 86400_000).toISOString().slice(0, 10), f(i)))
}

describe('dayOutcome', () => {
  it('takes the worst thing that happened, running above all', () => {
    expect(dayOutcome(day('d', { succeeded: 3, failed: 1, running: 1 }))).toBe('running')
    expect(dayOutcome(day('d', { succeeded: 3, failed: 2, partial: 1, missed: 1 }))).toBe('failed')
    expect(dayOutcome(day('d', { succeeded: 3, failed: 1, partial: 1, missed: 1 }))).toBe('partial')
    expect(dayOutcome(day('d', { succeeded: 3, missed: 1 }))).toBe('missed')
    expect(dayOutcome(day('d', { succeeded: 1 }))).toBe('ok')
    expect(dayOutcome(day('d'))).toBe('none')
  })
})

describe('calendarFetchDays', () => {
  it('starts the first week on a Monday, 53 weeks back', () => {
    expect(calendarFetchDays('2026-12-07')).toBe(52 * 7 + 1) // a Monday
    expect(calendarFetchDays('2026-12-03')).toBe(52 * 7 + 4) // a Thursday
    expect(calendarFetchDays('2026-12-06')).toBe(53 * 7) // a Sunday
  })
})

describe('buildCalendar', () => {
  it('lays days out in weeks by weekdays, Monday first', () => {
    // 2026-11-30 is a Monday, 2026-12-03 a Thursday.
    const grid = buildCalendar(days('2026-11-30', 4), null)
    expect(grid.weeks).toBe(1)
    expect(grid.cells.map((c) => [c.col, c.row])).toEqual([[0, 0], [0, 1], [0, 2], [0, 3]])

    const offset = buildCalendar(days('2026-12-02', 7), null) // starts on a Wednesday
    expect(offset.cells[0]).toMatchObject({ col: 0, row: 2 })
    expect(offset.cells[5]).toMatchObject({ date: '2026-12-07', col: 1, row: 0 })
    expect(offset.weeks).toBe(2)
  })

  it('dims the days before the scope began and grades the data added', () => {
    const grid = buildCalendar(days('2026-11-30', 5, (i) => ({ failed: 1, bytes: [0, 1, 25, 100, 0][i] })), '2026-12-01T10:00:00Z')
    expect(grid.cells[0]).toMatchObject({ before: true, outcome: 'none' })
    expect(grid.cells[1]).toMatchObject({ before: false, outcome: 'failed' })
    expect(grid.cells.map((c) => c.level)).toEqual([0, 1, 2, 4, 0])
  })

  it('names each month over the week it begins in', () => {
    const grid = buildCalendar(days('2026-09-28', 70), null)
    expect(grid.months).toEqual([
      { col: 0, label: 'Oct' },
      { col: 4, label: 'Nov' },
      { col: 9, label: 'Dec' },
    ])
    // The opening month is named only when there is room before the next.
    expect(buildCalendar(days('2026-10-26', 20), null).months.map((m) => m.label)).toEqual(['Nov'])
  })
})

describe('labels', () => {
  it('says what happened on a day', () => {
    const [cell] = buildCalendar([day('2026-11-21', { succeeded: 4, failed: 2, partial: 1, missed: 1, bytes: 1536 })], null).cells
    expect(cellLabel(cell!)).toBe('Sat, Nov 21: 4 succeeded, 1 partial, 1 failed, 1 scheduled run missed, 1.5 KB added')
    const [empty] = buildCalendar([day('2026-11-22')], null).cells
    expect(cellLabel(empty!)).toBe('Sun, Nov 22: no backups')
    const [before] = buildCalendar([day('2026-11-22')], '2026-11-23').cells
    expect(cellLabel(before!)).toBe('Sun, Nov 22: before backups began')
  })

  it('formats dates as UTC days in the locale', () => {
    expect(formatCalendarDate('2026-01-01')).toBe('Thu, Jan 1')
    i18n.global.locale.value = 'zh-CN'
    expect(formatCalendarDate('2026-01-01')).toContain('1月1日')
  })

  it('counts the days of each kind, leaving out days before the start', () => {
    const grid = buildCalendar([
      day('2026-11-29', { failed: 1 }),
      day('2026-11-30', { succeeded: 1 }),
      day('2026-12-01', { succeeded: 1, failed: 1, partial: 1 }),
      day('2026-12-02', { failed: 1 }),
      day('2026-12-03', { missed: 1 }),
    ], '2026-11-30')
    expect(calendarTotals(grid.cells)).toEqual({ active: 3, failed: 1, partial: 1, missed: 1 })
  })
})
