import { describe, expect, it } from 'vitest'
import type { Destination } from '@/types'
import { destinationHealth, retentionRules } from './destinationHealth'

const base = {
    enabled: true,
    maintenance: null,
    last_check_status: 'succeeded',
    retention_needs_review: false,
    check_enabled: true,
    check_schedule: '0 3 * * 0',
    retention_agent_id: 'a1',
    repo_initialized_at: '2026-10-01T00:00:00Z',
    retention_last: 0,
    retention_hourly: 0,
    retention_daily: 7,
    retention_weekly: 4,
    retention_monthly: 12,
    retention_yearly: 0,
} as unknown as Destination

describe('destinationHealth', () => {
    it('is healthy when nothing is wrong', () => {
        expect(destinationHealth(base)).toMatchObject({ status: 'healthy', label: 'Healthy' })
    })

    it('puts maintenance first, then a disabled destination', () => {
        const maintenance = { since: '', by: '', repair_job_id: '', effective: true }
        expect(destinationHealth({ ...base, maintenance, last_check_status: 'failed' }).status).toBe('warning')
        expect(destinationHealth({ ...base, enabled: false, last_check_status: 'failed' }).status).toBe('idle')
    })

    it('fails on a failed integrity check and points to the Integrity tab', () => {
        expect(destinationHealth({ ...base, last_check_status: 'failed' })).toMatchObject({ status: 'failing', tab: 'integrity' })
    })

    it('warns when retention needs review or checks have no agent to run them', () => {
        expect(destinationHealth({ ...base, retention_needs_review: true })).toMatchObject({ status: 'warning', tab: 'retention' })
        expect(destinationHealth({ ...base, retention_agent_id: '' })).toMatchObject({ status: 'warning', tab: 'integrity' })
    })

    it('warns when checks are on without a schedule, not when they are off', () => {
        expect(destinationHealth({ ...base, check_schedule: '' })).toMatchObject({ status: 'warning', label: 'Checks not scheduled', tab: 'integrity' })
        expect(destinationHealth({ ...base, check_enabled: false, check_schedule: '' }).status).toBe('healthy')
    })

    it('is idle before the first backup', () => {
        expect(destinationHealth({ ...base, repo_initialized_at: '' }).status).toBe('idle')
    })
})

describe('retentionRules', () => {
    it('keeps only the rules that keep something, in order', () => {
        expect(retentionRules(base)).toEqual([
            { key: 'daily', count: 7 },
            { key: 'weekly', count: 4 },
            { key: 'monthly', count: 12 },
        ])
    })
})
