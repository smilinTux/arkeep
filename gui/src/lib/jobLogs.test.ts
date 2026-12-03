import { describe, expect, it } from 'vitest'
import { mergeJobLogs } from './jobLogs'
import type { JobLog } from '@/types'

const line = (id: string, message: string, timestamp: string, level: JobLog['level'] = 'info'): JobLog =>
    ({ id, level, message, timestamp })

describe('mergeJobLogs', () => {
    it('shows a line that is both stored and received live once', () => {
        const stored = [line('s1', 'backup started', '2026-12-03T02:52:00Z')]
        const live = [line('x1', 'backup started', '2026-12-03T02:52:00Z')]
        expect(mergeJobLogs(stored, live).map((l) => l.id)).toEqual(['s1'])
    })

    it('fills in the lines missed live and keeps the live ones not stored yet, in time order', () => {
        const stored = [
            line('s1', 'backup started', '2026-12-03T02:52:00Z'),
            line('s2', 'backing up to destination usb', '2026-12-03T02:52:01Z'),
        ]
        const live = [
            line('x3', 'destination usb done', '2026-12-03T02:53:10Z'),
            line('x2', 'backing up to destination usb', '2026-12-03T02:52:01Z'),
        ]
        expect(mergeJobLogs(stored, live).map((l) => l.message)).toEqual([
            'backup started', 'backing up to destination usb', 'destination usb done',
        ])
    })

    it('keeps a line sent twice in the same second twice', () => {
        const stored = [line('s1', 'retry', '2026-12-03T02:52:00Z')]
        const live = [line('x1', 'retry', '2026-12-03T02:52:00Z'), line('x2', 'retry', '2026-12-03T02:52:00Z')]
        expect(mergeJobLogs(stored, live)).toHaveLength(2)
    })

    it('matches timestamps with and without fractions of a second', () => {
        const stored = [line('s1', 'done', '2026-12-03T02:52:00.734Z')]
        const live = [line('x1', 'done', '2026-12-03T02:52:00Z')]
        expect(mergeJobLogs(stored, live)).toHaveLength(1)
    })

    it('tells lines of different levels apart', () => {
        const stored = [line('s1', 'disk full', '2026-12-03T02:52:00Z', 'warn')]
        const live = [line('x1', 'disk full', '2026-12-03T02:52:00Z', 'error')]
        expect(mergeJobLogs(stored, live)).toHaveLength(2)
    })

    it('keeps what it shows when a refetch returns the same stored lines', () => {
        const stored = [line('s1', 'backup started', '2026-12-03T02:52:00Z')]
        expect(mergeJobLogs(stored, stored)).toEqual(stored)
    })
})
