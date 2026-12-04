import { describe, expect, it } from 'vitest'
import {
    averageRate,
    createRateMeter,
    currentDestinationId,
    finishingUpload,
    progressFromEvent,
    readingSecondsLeft,
    readingUpload,
    secondsLeft,
    backupStage,
    runningPercent,
    splitPath,
    wholePercent,
} from './jobProgress'
import type { JobDestination } from '@/types'

describe('progressFromEvent', () => {
    const now = new Date('2026-12-03T02:53:04Z')

    it('keeps the figures, the estimate and the destination of a backup event', () => {
        expect(progressFromEvent({
            message_type: 'status', percent_done: 0.58, files_new: 0, files_done: 123, total_files: 127,
            bytes_done: 2436, total_bytes: 4200, seconds_elapsed: 3, seconds_remaining: 41,
            destination_id: 'd-1', source: 'pg', current_files: ['/a'],
        }, now)).toEqual({
            destination_id: 'd-1', source: 'pg', percent_done: 0.58, bytes_done: 2436, total_bytes: 4200,
            files_done: 123, total_files: 127, seconds_elapsed: 3, seconds_remaining: 41,
            updated_at: '2026-12-03T02:53:04.000Z',
        })
    })

    it('keeps the upload estimate the agent adds to a throttled backup', () => {
        const upload_estimate = { limit_bytes_per_second: 1024, total_bytes: 4096, bytes_done: 1024, seconds_remaining: 3 }
        const p = progressFromEvent({
            message_type: 'status', percent_done: 1, files_new: 0, files_done: 1, total_files: 1,
            bytes_done: 4000, total_bytes: 4000, upload_estimate,
        }, now)
        expect(p.upload_estimate).toEqual(upload_estimate)
    })

    it('turns a check phase count into a share of the phase', () => {
        const p = progressFromEvent({ message_type: 'check_status', phase: 'data', done: 3, total: 12, unit: 'packs' }, now)
        expect(p.phase).toBe('data')
        expect(p.percent_done).toBeCloseTo(0.25)
        expect(progressFromEvent({ message_type: 'check_status', phase: 'structure', done: 0, total: 0, unit: '' }, now).percent_done).toBe(0)
    })
})

describe('averageRate and secondsLeft', () => {
    it('averages the bytes over the time restic measured', () => {
        expect(averageRate({ bytes_done: 4_000, seconds_elapsed: 4 })).toBe(1_000)
        expect(averageRate({ bytes_done: 4_000, seconds_elapsed: 0 })).toBeNull()
    })

    it("prefers restic's estimate, then the bytes left at the rate", () => {
        expect(secondsLeft({ seconds_remaining: 41, bytes_done: 0, total_bytes: 100 }, 1)).toBe(41)
        expect(secondsLeft({ bytes_done: 600, total_bytes: 1_000 }, 100)).toBe(4)
        expect(secondsLeft({ bytes_done: 600, total_bytes: 1_000 }, null)).toBeNull()
        expect(secondsLeft({ bytes_done: 1_000, total_bytes: 1_000 }, 100)).toBeNull()
    })

    it('gives no time left once everything is read, even with an estimate from restic', () => {
        expect(secondsLeft({ percent_done: 1, seconds_remaining: 3, bytes_done: 64, total_bytes: 64 }, 100)).toBeNull()
    })
})

describe('backupStage and runningPercent', () => {
    const p = (percent_done: number, bytes_done: number, total_bytes: number, total_files = 10) =>
        ({ percent_done, bytes_done, total_bytes, total_files })

    it('counts, then reads, then finishes', () => {
        expect(backupStage(p(0, 0, 0, 0))).toBe('counting')
        expect(backupStage(p(0.4, 40, 100))).toBe('reading')
        expect(backupStage(p(1, 100, 100))).toBe('finishing')
        // restic may round percent_done below 1 with every byte read.
        expect(backupStage(p(0.9999, 100, 100))).toBe('finishing')
    })

    it('never shows 100% while the job runs, and no share at all once everything is read', () => {
        expect(runningPercent(p(0.5, 50, 100))).toBe(50)
        expect(runningPercent(p(0.997, 997, 1_000))).toBe(99)
        expect(runningPercent(p(1, 64, 64))).toBeNull()
    })
})

describe('finishingUpload', () => {
    const est = (bytes_done: number, total_bytes = 4096, seconds_remaining = 3) =>
        ({ limit_bytes_per_second: 1024, total_bytes, bytes_done, seconds_remaining })
    const read = { percent_done: 1, bytes_done: 4000, total_bytes: 4000, total_files: 1 }

    it('gives the estimated upload once everything is read', () => {
        expect(finishingUpload({ ...read, upload_estimate: est(1024) })).toEqual({ done: 1024, total: 4096, rate: 1024, secondsLeft: 3 })
    })

    it('says nothing while reading, without an estimate, or once the estimate has caught up', () => {
        expect(finishingUpload({ percent_done: 0.5, bytes_done: 2000, total_bytes: 4000, total_files: 1, upload_estimate: est(1024) })).toBeNull()
        expect(finishingUpload(read)).toBeNull()
        expect(finishingUpload({ ...read, upload_estimate: est(4096, 4096, 0) })).toBeNull()
        expect(finishingUpload({ ...read, upload_estimate: est(0, 0, 0) })).toBeNull()
    })

    it('never says no time is left while bytes are left', () => {
        expect(finishingUpload({ ...read, upload_estimate: est(4095, 4096, 0) })?.secondsLeft).toBe(1)
    })
})

describe('createRateMeter', () => {
    it('measures the rate from successive byte counts', () => {
        const meter = createRateMeter()
        expect(meter.push(0, 0)).toBeNull()
        expect(meter.push(1_000_000, 1_000)).toBe(1_000_000)
        // A sample too close to the last one is not counted.
        expect(meter.push(9_000_000, 1_100)).toBe(1_000_000)
        // A slower second moves the average part of the way.
        const r = meter.push(1_500_000, 2_000)!
        expect(r).toBeLessThan(1_000_000)
        expect(r).toBeGreaterThan(500_000)
    })

    it('starts over when the count goes down (the next destination)', () => {
        const meter = createRateMeter()
        meter.push(0, 0)
        meter.push(5_000, 1_000)
        expect(meter.push(10, 2_000)).toBeNull()
        expect(meter.push(2_010, 3_000)).toBe(2_000)
    })
})

describe('currentDestinationId', () => {
    const dest = (id: string, status: string) => ({ destination_id: id, status }) as JobDestination

    it('takes the destination the progress names', () => {
        expect(currentDestinationId({ destinations: [dest('a', 'pending'), dest('b', 'pending')] }, { destination_id: 'b' })).toBe('b')
    })

    it('moves on once the destination it names has its result', () => {
        expect(currentDestinationId({ destinations: [dest('a', 'succeeded'), dest('b', 'pending')] }, { destination_id: 'a' })).toBe('b')
    })

    it('falls back to the first destination without a result', () => {
        expect(currentDestinationId({ destinations: [dest('a', 'succeeded'), dest('b', 'pending')] }, null)).toBe('b')
        expect(currentDestinationId({ destinations: [dest('a', 'succeeded')] }, {})).toBeNull()
        expect(currentDestinationId({}, null)).toBeNull()
    })
})

describe('wholePercent', () => {
    it.each([[57.99999999, 58], [99.6, 99], [100, 100], [0, 0]])('%s shows as %s', (p, want) => {
        expect(wholePercent(p)).toBe(want)
    })
})

describe('splitPath', () => {
    it.each([
        ['/srv/photos/clip-4.mov', '/srv/photos/', 'clip-4.mov'],
        ['C:\\Users\\ana\\notes.txt', 'C:\\Users\\ana\\', 'notes.txt'],
        ['pg-dump', '', 'pg-dump'],
        ['/srv/photos/', '', '/srv/photos/'],
    ])('%s', (path, dir, name) => {
        expect(splitPath(path)).toEqual({ dir, name })
    })
})

describe('readingUpload and readingSecondsLeft', () => {
    const est = (bytes_done: number, total_bytes = 4096, seconds_remaining = 3) =>
        ({ limit_bytes_per_second: 1024, total_bytes, bytes_done, seconds_remaining })
    const reading = { percent_done: 0.5, bytes_done: 2000, total_bytes: 4000, total_files: 2, seconds_remaining: 10 }

    it('gives the estimate while restic reads, and adds its backlog to the time left', () => {
        expect(readingUpload({ ...reading, upload_estimate: est(1024) })).toEqual({ done: 1024, total: 4096, rate: 1024, backlogSeconds: 3 })
        expect(readingSecondsLeft({ ...reading, upload_estimate: est(1024) })).toBe(13)
    })

    it('says nothing once everything is read, or without an estimate', () => {
        expect(readingUpload({ ...reading, percent_done: 1, bytes_done: 4000, upload_estimate: est(1024) })).toBeNull()
        expect(readingUpload(reading)).toBeNull()
        expect(readingUpload({ ...reading, upload_estimate: est(0, 0, 0) })).toBeNull()
        expect(readingSecondsLeft(reading)).toBeNull()
    })

    it('gives no time left for a command backup, whose output has no total', () => {
        // restic reports a meaningless seconds_remaining without a total.
        const command = { percent_done: 0, bytes_done: 2000, total_bytes: 0, total_files: 1, seconds_remaining: 359255742281 }
        expect(readingUpload({ ...command, upload_estimate: est(1024, 2000, 1) })).toEqual({ done: 1024, total: 2000, rate: 1024, backlogSeconds: 1 })
        expect(readingSecondsLeft({ ...command, upload_estimate: est(1024, 2000, 1) })).toBeNull()
    })
})
