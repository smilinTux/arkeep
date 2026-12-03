import { describe, expect, it } from 'vitest'
import { dayRangeFromQuery, dayRangeToInstants, parseDay, presetRange } from './dateRange'

describe('parseDay', () => {
    it.each(['2026-03-10'])('reads %s', (v) => {
        expect(parseDay(v)?.toString()).toBe(v)
    })

    it.each([undefined, '', '2026-3-10', '2026-02-30', 'yesterday', ['2026-03-10']])('ignores %s', (v) => {
        expect(parseDay(v)).toBeUndefined()
    })
})

describe('dayRangeFromQuery', () => {
    it('reads a range', () => {
        expect(dayRangeFromQuery('2026-03-01', '2026-03-10')).toEqual({ from: '2026-03-01', to: '2026-03-10' })
    })

    it('puts a reversed range in order', () => {
        expect(dayRangeFromQuery('2026-03-10', '2026-03-01')).toEqual({ from: '2026-03-01', to: '2026-03-10' })
    })

    it('makes one day of a lone end', () => {
        expect(dayRangeFromQuery(undefined, '2026-03-10')).toEqual({ from: '2026-03-10', to: '2026-03-10' })
    })

    it('is empty without valid days', () => {
        expect(dayRangeFromQuery('nope', undefined)).toBeNull()
    })
})

describe('dayRangeToInstants', () => {
    it('runs from local midnight to the midnight after the last day', () => {
        expect(dayRangeToInstants({ from: '2026-03-10', to: '2026-03-11' }, 'Europe/Rome')).toEqual({
            from: '2026-03-09T23:00:00.000Z',
            to: '2026-03-11T23:00:00.000Z',
        })
    })

    it('keeps whole days across a daylight saving change', () => {
        expect(dayRangeToInstants({ from: '2026-03-29', to: '2026-03-29' }, 'Europe/Rome')).toEqual({
            from: '2026-03-28T23:00:00.000Z',
            to: '2026-03-29T22:00:00.000Z',
        })
    })
})

describe('presetRange', () => {
    it('ends today and counts today', () => {
        const r = presetRange(7, 'UTC')
        const from = new Date(r.from + 'T00:00:00Z')
        const to = new Date(r.to + 'T00:00:00Z')
        expect((to.getTime() - from.getTime()) / 86_400_000).toBe(6)
    })
})
