import { describe, expect, it } from 'vitest'
import type { Destination } from '@/types'
import {
    hasWithinRule,
    isMaxUnused,
    isRetentionDuration,
    parseKeepTags,
    retentionOptionsBody,
    retentionOptionsDefaults,
    retentionOptionsFromDestination,
    retentionOptionsIssues,
    usesRetentionOptions,
} from './retentionOptions'

describe('retentionOptions', () => {
    it('accepts restic durations the server accepts', () => {
        for (const s of ['30d', '1y', '1y6m', '2y3m4d5h', '48h', '0y1d']) expect(isRetentionDuration(s)).toBe(true)
        for (const s of ['', '0d', '30', '1w', '30D', '1d1y', '-1d', '30 d', '100000d']) expect(isRetentionDuration(s)).toBe(false)
    })

    it('accepts max unused values the server accepts', () => {
        for (const s of ['', '5%', '100%', 'unlimited', '10G', '1024']) expect(isMaxUnused(s)).toBe(true)
        for (const s of ['101%', '5.5%', '10GB', 'half']) expect(isMaxUnused(s)).toBe(false)
    })

    it('splits keep tags on commas and spaces', () => {
        expect(parseKeepTags(' keep, audit:2026  legal ,')).toEqual(['keep', 'audit:2026', 'legal'])
        expect(parseKeepTags('')).toEqual([])
    })

    it('sends nothing new for the defaults', () => {
        expect(retentionOptionsBody(retentionOptionsDefaults())).toEqual({
            retention_within: '', retention_within_hourly: '', retention_within_daily: '',
            retention_within_weekly: '', retention_within_monthly: '', retention_within_yearly: '',
            retention_keep_tags: [], prune_schedule: '', prune_max_unused: '',
        })
        expect(hasWithinRule(retentionOptionsDefaults())).toBe(false)
        expect(retentionOptionsIssues(retentionOptionsDefaults())).toEqual([])
    })

    it('round-trips a destination', () => {
        const dest = {
            retention_within: '', retention_within_hourly: '', retention_within_daily: '30d',
            retention_within_weekly: '', retention_within_monthly: '', retention_within_yearly: '',
            retention_keep_tags: ['keep', 'audit'], prune_schedule: '0 5 * * 6', prune_max_unused: '10%',
        } as unknown as Destination
        const values = retentionOptionsFromDestination(dest)
        expect(values.prune_separate).toBe(true)
        expect(values.retention_keep_tags).toBe('keep, audit')
        expect(retentionOptionsBody(values)).toMatchObject({
            retention_within_daily: '30d', retention_keep_tags: ['keep', 'audit'],
            prune_schedule: '0 5 * * 6', prune_max_unused: '10%',
        })
        expect(usesRetentionOptions(dest)).toBe(true)
        // Prune switched off: the sweep prunes again.
        expect(retentionOptionsBody({ ...values, prune_separate: false }).prune_schedule).toBe('')
    })

    it('reports each invalid field', () => {
        const issues = retentionOptionsIssues({
            ...retentionOptionsDefaults(),
            retention_within_weekly: '3 weeks',
            retention_keep_tags: 'keep, keep',
            prune_separate: true,
            prune_schedule: ' ',
            prune_max_unused: 'lots',
        })
        expect(issues).toEqual([
            { field: 'retention_within_weekly', key: 'invalidDuration' },
            { field: 'retention_keep_tags', key: 'invalidKeepTag' },
            { field: 'prune_max_unused', key: 'invalidMaxUnused' },
            { field: 'prune_schedule', key: 'pruneScheduleRequired' },
        ])
    })
})
