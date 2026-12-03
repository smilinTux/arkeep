import { describe, expect, it } from 'vitest'
import { formatPercent, formatRatio, growthPoints, projectSize, savedFraction } from './space'
import type { SpaceGrowth } from '@/types'
import { EMPTY_VALUE } from '@/lib/format'

const growth = (bytesPerDay: number): SpaceGrowth => ({ method: 'history', bytes_per_day: bytesPerDay, basis_days: 30 })

describe('formatRatio', () => {
    it('shows one decimal below 10 and none above', () => {
        expect(formatRatio(4.236)).toBe('4.2×')
        expect(formatRatio(1)).toBe('1.0×')
        expect(formatRatio(27.6)).toBe('28×')
    })
    it('shows the empty value when unknown', () => {
        expect(formatRatio(0)).toBe(EMPTY_VALUE)
        expect(formatRatio(undefined)).toBe(EMPTY_VALUE)
        expect(formatRatio(Number.NaN)).toBe(EMPTY_VALUE)
    })
})

describe('formatPercent', () => {
    it('rounds to whole percent', () => {
        expect(formatPercent(0.764)).toBe('76%')
    })
})

describe('savedFraction', () => {
    it('is the part of the logical size not stored', () => {
        expect(savedFraction(1000, 250)).toBe(0.75)
    })
    it('is null when a size is unknown and never negative', () => {
        expect(savedFraction(0, 250)).toBeNull()
        expect(savedFraction(1000, 0)).toBeNull()
        expect(savedFraction(100, 250)).toBe(0)
    })
})

describe('projectSize', () => {
    it('extends the current size by the daily growth', () => {
        expect(projectSize(1000, growth(10), 30)).toBe(1300)
    })
    it('stops at zero when the repository shrinks, and is null without growth', () => {
        expect(projectSize(100, growth(-10), 30)).toBe(0)
        expect(projectSize(100, null, 30)).toBeNull()
    })
})

describe('growthPoints', () => {
    const history = [
        { at: '2026-11-01T00:00:00Z', size_bytes: 1000 },
        { at: '2026-11-11T00:00:00Z', size_bytes: 1100 },
    ]
    it('continues the history with a projection from its newest point', () => {
        const pts = growthPoints(history, 1100, growth(10), 30)
        expect(pts).toHaveLength(3)
        expect(pts[0]).toEqual({ t: Date.parse('2026-11-01T00:00:00Z'), stored: 1000 })
        expect(pts[1]).toEqual({ t: Date.parse('2026-11-11T00:00:00Z'), stored: 1100, projected: 1100 })
        expect(pts[2]).toEqual({ t: Date.parse('2026-12-11T00:00:00Z'), projected: 1400 })
    })
    it('shows the history alone without growth', () => {
        expect(growthPoints(history, 1100, null, 30)).toHaveLength(2)
    })
    it('starts from the current size when there is no history', () => {
        const now = Date.parse('2026-12-03T00:00:00Z')
        const pts = growthPoints([], 500, growth(5), 10, now)
        expect(pts).toEqual([{ t: now, stored: 500, projected: 500 }, { t: now + 10 * 86_400_000, projected: 550 }])
        expect(growthPoints([], 0, growth(5), 10)).toEqual([])
    })
})
