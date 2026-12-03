import { describe, expect, it } from 'vitest'
import { groupByPolicy, groupKey, groupListQuery, timelineDay, timelineStart, type SnapshotGroup } from './snapshotGroups'

function group(policy: string | null, host: string, lastAt: string, count = 1, size = 10): SnapshotGroup {
    return {
        policy_id: policy,
        policy_name: policy ? `policy ${policy}` : '',
        policy_deleted: false,
        hostname: host,
        count,
        size_bytes: size,
        first_at: lastAt,
        last_at: lastAt,
        timeline: [],
    }
}

describe('groupByPolicy', () => {
    it('puts hosts under their policy in the order of their newest host', () => {
        const policies = groupByPolicy([
            group('a', 'web-01', '2026-03-10T10:00:00Z', 3, 100),
            group(null, 'old-nas', '2026-03-09T10:00:00Z'),
            group('b', 'db-01', '2026-03-08T10:00:00Z'),
            group('a', 'web-02', '2026-03-07T10:00:00Z', 2, 50),
        ])
        expect(policies.map((p) => p.key)).toEqual(['a', 'b', 'none'])
        expect(policies[0]).toMatchObject({
            policyName: 'policy a',
            count: 5,
            sizeBytes: 150,
            lastAt: '2026-03-10T10:00:00Z',
        })
        expect(policies[0]!.hosts.map((h) => h.hostname)).toEqual(['web-01', 'web-02'])
        expect(policies[2]!.policyId).toBeNull()
    })

    it('returns nothing for no groups', () => {
        expect(groupByPolicy([])).toEqual([])
    })
})

describe('timeline', () => {
    it('starts at local midnight so the last day is today', () => {
        const start = timelineStart(30, new Date(2026, 2, 31, 15, 30))
        expect(start).toEqual(new Date(2026, 2, 2))
        expect(timelineDay(start, 1).getTime() - start.getTime()).toBe(24 * 60 * 60 * 1000)
    })
})

describe('group keys and links', () => {
    it('tells groups apart and links to their snapshots', () => {
        expect(groupKey(group('a', 'web-01', ''))).toBe('a/web-01')
        expect(groupKey(group(null, 'old-nas', ''))).toBe('none/old-nas')
        expect(groupListQuery(group(null, 'old-nas', ''))).toEqual({ view: 'list', policy_id: 'none', hostname: 'old-nas' })
    })
})
