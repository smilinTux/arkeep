import { describe, expect, it } from 'vitest'
import {
  axisTickIndexes,
  byteAxisUnit,
  isActivityRange,
  successRate,
  summarizeActivity,
  type ActivityResponse,
} from './activity'

// window builds an activity answer of jobs.length days, from [succeeded,
// failed] pairs and the bytes added each day.
function window(jobs: [number, number][], bytes: number[] = []): ActivityResponse {
  const date = (i: number) => `2026-01-${String(i + 1).padStart(2, '0')}`
  return {
    days: jobs.length,
    job_activity: jobs.map(([succeeded, failed], i) => ({ date: date(i), succeeded, failed })),
    size_activity: jobs.map((_, i) => ({ date: date(i), size_bytes: bytes[i] ?? 0 })),
  }
}

describe('successRate', () => {
  it('is the share of finished jobs that succeeded', () => {
    expect(successRate(3, 1)).toBe(0.75)
    expect(successRate(0, 2)).toBe(0)
  })

  it('is null without finished jobs, not 0 or 100%', () => {
    expect(successRate(0, 0)).toBeNull()
  })
})

describe('summarizeActivity', () => {
  it('summarises the last range days and compares them with the range before', () => {
    // Previous 3 days: 4 of 5 succeeded (80%). Last 3 days: 9 of 10 (90%).
    const s = summarizeActivity(window([[1, 1], [2, 0], [1, 0], [3, 0], [0, 0], [6, 1]], [9, 9, 9, 100, 0, 200]), 3)
    expect(s.days.map((d) => d.date)).toEqual(['2026-01-04', '2026-01-05', '2026-01-06'])
    expect(s.current).toEqual({ succeeded: 9, partial: 0, failed: 1, total: 10, rate: 0.9, bytes: 300 })
    expect(s.previous).toEqual({ succeeded: 4, partial: 0, failed: 1, total: 5, rate: 0.8, bytes: 27 })
    expect(s.rateDelta).toBeCloseTo(10)
    expect(s.bytesPerDay).toBe(100)
  })

  it('gives each day its rate, null on a day without finished jobs', () => {
    const s = summarizeActivity(window([[1, 1], [0, 0]], [5, 0]), 2)
    expect(s.days).toEqual([
      { date: '2026-01-01', succeeded: 1, partial: 0, failed: 1, total: 2, rate: 0.5, bytes: 5 },
      { date: '2026-01-02', succeeded: 0, partial: 0, failed: 0, total: 0, rate: null, bytes: 0 },
    ])
  })

  it('splits partial successes out of the failed jobs and counts them as failures in the rate', () => {
    const answer = window([[2, 3]])
    answer.job_activity[0]!.partial = 1
    const s = summarizeActivity(answer, 1)
    expect(s.days[0]).toMatchObject({ succeeded: 2, partial: 1, failed: 2, total: 5, rate: 0.4 })
    expect(s.current).toMatchObject({ succeeded: 2, partial: 1, failed: 2, total: 5, rate: 0.4 })
  })

  it('has no comparison when the window holds only the range', () => {
    const s = summarizeActivity(window([[1, 0], [1, 0]]), 2)
    expect(s.previous).toBeNull()
    expect(s.rateDelta).toBeNull()
  })

  it('has no rate change when either period finished nothing', () => {
    expect(summarizeActivity(window([[0, 0], [1, 0]]), 1).rateDelta).toBeNull()
    expect(summarizeActivity(window([[1, 0], [0, 0]]), 1).rateDelta).toBeNull()
  })

  it('handles an empty answer', () => {
    const s = summarizeActivity(window([]), 7)
    expect(s.days).toEqual([])
    expect(s.current.rate).toBeNull()
    expect(s.bytesPerDay).toBe(0)
  })
})

describe('byteAxisUnit', () => {
  it('picks the unit of the largest value, base 1024', () => {
    expect(byteAxisUnit(0)).toEqual({ divisor: 1, unit: 'B' })
    expect(byteAxisUnit(512)).toEqual({ divisor: 1, unit: 'B' })
    expect(byteAxisUnit(3 * 1024 ** 2)).toEqual({ divisor: 1024 ** 2, unit: 'MB' })
    expect(byteAxisUnit(1024 ** 3)).toEqual({ divisor: 1024 ** 3, unit: 'GB' })
  })
})

describe('axisTickIndexes', () => {
  it('labels every day of a short range', () => {
    expect(axisTickIndexes(7)).toEqual([0, 1, 2, 3, 4, 5, 6])
  })

  it('spaces the labels of a long range evenly and always labels today', () => {
    const ticks = axisTickIndexes(30)
    expect(ticks.length).toBeLessThanOrEqual(7)
    expect(ticks.at(-1)).toBe(29)
    expect(new Set(ticks.slice(1).map((v, i) => v - ticks[i]!)).size).toBe(1)
  })

  it('has no labels without days', () => {
    expect(axisTickIndexes(0)).toEqual([])
  })
})

describe('isActivityRange', () => {
  it('accepts the offered ranges only', () => {
    expect(isActivityRange(14)).toBe(true)
    expect(isActivityRange(10)).toBe(false)
    expect(isActivityRange('7')).toBe(false)
  })
})
