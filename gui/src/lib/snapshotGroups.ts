/**
 * Snapshot groups: what GET /api/v1/snapshots/groups returns (one row per
 * policy and host) and the helpers the Snapshots page uses to show them under
 * their policy with a per-day timeline.
 */

/** The policy_id filter value for imported snapshots of no policy. */
export const NO_POLICY = 'none'

/** Days in the timeline of a group. */
export const TIMELINE_DAYS = 30

export interface SnapshotGroup {
    /** Null for imported snapshots that belong to no policy. */
    policy_id: string | null
    policy_name: string
    policy_deleted: boolean
    hostname: string
    count: number
    /** What the snapshots added to their repositories. */
    size_bytes: number
    first_at: string
    last_at: string
    /** Snapshots per day from timeline_from, oldest first. */
    timeline: number[]
}

export interface SnapshotGroupsResponse {
    items: SnapshotGroup[]
    timeline_from: string
    timeline_days: number
}

/** The hosts of one policy (or of no policy), newest first. */
export interface PolicyGroup {
    key: string
    policyId: string | null
    policyName: string
    policyDeleted: boolean
    hosts: SnapshotGroup[]
    count: number
    sizeBytes: number
    lastAt: string
}

/** groupKey tells one policy and host apart from the others. */
export function groupKey(g: Pick<SnapshotGroup, 'policy_id' | 'hostname'>): string {
    return `${g.policy_id ?? NO_POLICY}/${g.hostname}`
}

/**
 * groupByPolicy puts the host groups under their policy. Policies keep the
 * order of their newest host (the server sorts groups by their last snapshot),
 * and the snapshots of no policy come last.
 */
export function groupByPolicy(groups: SnapshotGroup[]): PolicyGroup[] {
    const byKey = new Map<string, PolicyGroup>()
    for (const g of groups) {
        const key = g.policy_id ?? NO_POLICY
        let policy = byKey.get(key)
        if (!policy) {
            policy = {
                key,
                policyId: g.policy_id,
                policyName: g.policy_name,
                policyDeleted: g.policy_deleted,
                hosts: [],
                count: 0,
                sizeBytes: 0,
                lastAt: g.last_at,
            }
            byKey.set(key, policy)
        }
        policy.hosts.push(g)
        policy.count += g.count
        policy.sizeBytes += g.size_bytes
        if (Date.parse(g.last_at) > Date.parse(policy.lastAt)) policy.lastAt = g.last_at
    }
    const policies = [...byKey.values()]
    const none = policies.findIndex((p) => p.policyId === null)
    if (none >= 0) policies.push(...policies.splice(none, 1))
    return policies
}

/**
 * timelineStart is local midnight `days - 1` days before `now`, so a timeline
 * of `days` days ends with today. Days are counted as 24 hours from there, so
 * across a daylight saving change the buckets are an hour off midnight.
 */
export function timelineStart(days: number, now: Date = new Date()): Date {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate())
    start.setDate(start.getDate() - (days - 1))
    return start
}

/** timelineDay is the start of bucket `index` of a timeline from `from`. */
export function timelineDay(from: Date, index: number): Date {
    return new Date(from.getTime() + index * 24 * 60 * 60 * 1000)
}

/**
 * groupListQuery is the Snapshots list query that shows exactly the
 * snapshots of a group, for "show all".
 */
export function groupListQuery(g: Pick<SnapshotGroup, 'policy_id' | 'hostname'>): Record<string, string> {
    return { view: 'list', policy_id: g.policy_id ?? NO_POLICY, hostname: g.hostname }
}
