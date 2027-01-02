/**
 * Logic of the fleet health section of the dashboard, kept apart from the
 * components so it is easy to test: the plain-language headline, the reason
 * a machine or policy is not healthy, the list of what needs attention and
 * the status of each day of a sparkline.
 *
 * The server judges health (GET /api/v1/dashboard/health,
 * server/internal/api/dashboards.go); this only puts it into words.
 */

import { i18n } from '@/i18n'
import { formatSpan } from '@/lib/format'
import type { Status } from '@/lib/status'
import { unusualReasons } from '@/lib/unusual'
import type { UnusualFinding } from '@/types'

/** Mirrors dayJobActivityResponse: partial is part of failed. */
export interface HealthDay {
    date: string // "YYYY-MM-DD", a UTC day
    succeeded: number
    failed: number
    partial: number
}

/** Mirrors failingDestinationResponse. */
export interface FailingDestination {
    destination_id: string
    name: string
    since: string // end of the first failed run since its last success
    runs: number
}

/** Mirrors healthJobResponse: a policy's latest finished backup. */
export interface HealthJob {
    id: string
    status: string
    partial: boolean
    ended_at: string | null
}

/** Mirrors failedRestoreTestResponse. */
export interface FailedRestoreTest {
    destination_id: string
    name: string
    job_id: string | null
    at: string | null
}

/** Mirrors policyHealthResponse. */
export interface PolicyHealth {
    policy_id: string
    name: string
    enabled: boolean
    health: Status
    running: boolean
    /** The backup that runs or waits now; null when none does. */
    running_job_id?: string | null
    created_at: string
    last_success_at: string | null
    stale_after_hours: number
    last_job: HealthJob | null
    failing_destinations: FailingDestination[]
    /** Its newest unusual backup nobody has reviewed yet; null when none. */
    unusual?: (UnusualFinding & { snapshot_id: string; created_at: string }) | null
    /** The destination whose last restore test failed, oldest first; null when none. */
    failed_restore_test?: FailedRestoreTest | null
}

export type MaintenanceKind = 'retention' | 'check'

/** Mirrors overdueMaintenanceResponse. */
export interface OverdueMaintenance {
    destination_id: string
    name: string
    kind: MaintenanceKind
    last_success_at: string | null
}

/** Mirrors machineHealthResponse: policies come worst first. */
export interface MachineHealth {
    agent_id: string
    name: string
    online: boolean
    last_seen_at: string | null
    health: Status
    last_success_at: string | null
    days: HealthDay[]
    policies: PolicyHealth[]
    /** Overdue retention and checks of the destinations it maintains, oldest first. */
    overdue_maintenance?: OverdueMaintenance[]
}

/** Mirrors maintenanceHealthResponse. */
export interface MaintenanceHealth {
    overdue: boolean
    last_success_at: string | null
    stale_after_hours: number
    stale_since: string | null
}

/** Mirrors destinationHealthResponse: retention and check are null when not on schedule. */
export interface DestinationHealth {
    destination_id: string
    name: string
    health: Status
    agent_id: string | null
    retention: MaintenanceHealth | null
    check: MaintenanceHealth | null
}

/**
 * Mirrors serverBackupHealthResponse: the server's own backup (ADR 0100),
 * judged like a policy: failing when its last run failed, stale when overdue.
 */
export interface ServerBackupHealth {
    health: Status
    enabled: boolean
    overdue: boolean
    last_status: string
    last_job_id: string
    last_success_at: string | null
    stale_after_hours: number
}

/**
 * Mirrors fleetHealthResponse: machines and destinations come worst first.
 * server_backup is there for an admin only.
 */
export interface FleetHealthResponse {
    generated_at: string
    days: number
    machines: MachineHealth[]
    destinations?: DestinationHealth[]
    server_backup?: ServerBackupHealth | null
}

/** Statuses that put a policy on the needs-attention list. */
const ATTENTION: readonly Status[] = ['failing', 'stale', 'warning']

/** Worst first, as the server sorts. */
const RANK: Record<Status, number> = { failing: 0, stale: 1, warning: 2, running: 3, healthy: 4, idle: 5 }

/** True when status calls for someone to look. */
export function needsAttention(status: Status): boolean {
    return ATTENTION.includes(status)
}

const DAY_MS = 24 * 60 * 60 * 1000

export interface FleetSummary {
    total: number
    /** Machines failing, stale or with a warning. */
    attention: number
    /** Machines with a backup queued or running. */
    running: number
    /** Machines with something to judge: not idle. */
    watched: number
    /** Watched machines with a good backup in the last 24 hours. */
    recent: number
    /** The status the headline wears: the worst machine, or healthy. */
    status: Status
    /** The newest good backup across the fleet. */
    lastSuccessAt: string | null
}

export function summarizeFleet(machines: MachineHealth[], now: number = Date.now()): FleetSummary {
    let attention = 0, running = 0, watched = 0, recent = 0
    let status: Status = 'healthy'
    let lastSuccessAt: string | null = null
    let lastMs = -Infinity
    for (const m of machines) {
        if (needsAttention(m.health)) attention++
        if (m.health !== 'idle') watched++
        if (m.policies.some((p) => p.running)) running++
        if (RANK[m.health] < RANK[status]) status = m.health
        if (m.last_success_at) {
            const at = new Date(m.last_success_at).getTime()
            if (m.health !== 'idle' && now - at <= DAY_MS) recent++
            if (at > lastMs) { lastMs = at; lastSuccessAt = m.last_success_at }
        }
    }
    if (!needsAttention(status)) status = watched > 0 ? 'healthy' : 'idle'
    return { total: machines.length, attention, running, watched, recent, status, lastSuccessAt }
}

/** The one sentence on top of the dashboard. */
export function fleetHeadline(s: FleetSummary): string {
    const { t } = i18n.global
    if (s.total === 0) return t('dashboard.fleet.headline.empty')
    if (s.attention > 0) return t('dashboard.fleet.headline.attention', { n: s.attention, total: s.total }, s.attention)
    if (s.watched === 0) return t('dashboard.fleet.headline.nothingYet')
    if (s.recent === s.watched) return t('dashboard.fleet.headline.allRecent', { n: s.watched }, s.watched)
    return t('dashboard.fleet.headline.allOnSchedule', { n: s.watched }, s.watched)
}

function spanSince(at: string | null | undefined, now: number): string {
    return formatSpan(at ? (now - new Date(at).getTime()) / 1000 : null)
}

/**
 * Why a policy is not healthy, in a few words: "Offsite S3 failing for 12
 * days", "No good backup for 3 days". Null when healthy.
 * While it is being backed up again that comes first, with the percentage
 * when known: "Backing up now, 24%. Offsite S3 failing for 12 days".
 */
export function policyReason(p: PolicyHealth, now: number = Date.now(), percent: number | null = null): string | null {
    const { t } = i18n.global
    const reason = troubleReason(p, now)
    if (!isRetrying(p) || !reason) return reason
    return percent === null
        ? t('dashboard.fleet.reason.retrying', { reason })
        : t('dashboard.fleet.reason.retryingPercent', { reason, percent })
}

/**
 * True when a policy needs attention and one of its backups runs or waits. An
 * unusual backup or a failed restore test is not mended by the next one:
 * somebody has to look at it.
 */
export function isRetrying(p: PolicyHealth): boolean {
    return p.running && needsAttention(p.health) && !toReview(p) && !failedRestoreTest(p)
}

/** The unusual backup a policy waits for a review of, unless something worse is wrong. */
export function toReview(p: PolicyHealth): PolicyHealth['unusual'] {
    return p.health === 'warning' ? p.unusual ?? null : null
}

/** The failed restore test a policy warns about, unless something else comes first. */
export function failedRestoreTest(p: PolicyHealth): FailedRestoreTest | null {
    return p.health === 'warning' && !toReview(p) ? p.failed_restore_test ?? null : null
}

function troubleReason(p: PolicyHealth, now: number): string | null {
    const { t } = i18n.global
    const failing = p.failing_destinations
    const unusual = toReview(p)
    if (unusual) return t('dashboard.fleet.reason.unusual', { what: unusualReasons(unusual).join('; ') })
    const restoreTest = failedRestoreTest(p)
    if (restoreTest) return t('dashboard.fleet.reason.restoreTestFailed', { name: restoreTest.name })
    switch (p.health) {
        case 'failing':
        case 'warning':
            if (failing.length === 1) {
                return t('dashboard.fleet.reason.destinationFailing', { name: failing[0]!.name, span: spanSince(failing[0]!.since, now) })
            }
            if (failing.length > 1) {
                return t('dashboard.fleet.reason.destinationsFailing', { n: failing.length, span: spanSince(failing[0]!.since, now) })
            }
            // A partial success whose failing destination is gone (deleted
            // or detached since) is still a partial success.
            return t(p.health === 'warning' ? 'dashboard.fleet.reason.lastPartial' : 'dashboard.fleet.reason.lastFailed')
        case 'stale':
            return p.last_success_at
                ? t('dashboard.fleet.reason.noBackupFor', { span: spanSince(p.last_success_at, now) })
                : t('dashboard.fleet.reason.noBackupYet')
        case 'running':
            return t('dashboard.fleet.reason.running')
        case 'idle':
            return p.enabled ? t('dashboard.fleet.reason.notRunYet') : t('dashboard.fleet.reason.disabled')
        default:
            return null
    }
}

/**
 * Why a destination's retention or integrity check is overdue: "No
 * retention on Offsite S3 for 9 days".
 */
export function maintenanceReason(kind: MaintenanceKind, name: string, lastSuccessAt: string | null, now: number = Date.now()): string {
    const { t } = i18n.global
    const key = kind === 'retention' ? 'retention' : 'check'
    return lastSuccessAt
        ? t(`dashboard.fleet.reason.${key}OverdueFor`, { name, span: spanSince(lastSuccessAt, now) })
        : t(`dashboard.fleet.reason.${key}OverdueNever`, { name })
}

/**
 * Why a machine is not healthy: the reason of its worst policy, naming it
 * when it has several and counting the others that need attention too. A
 * machine made stale by the overdue maintenance of a destination it runs
 * the maintenance of says that instead.
 */
export function machineReason(m: MachineHealth, now: number = Date.now()): string | null {
    const { t } = i18n.global
    if (m.health === 'healthy') return null
    const overdue = m.overdue_maintenance ?? []
    const worst = m.policies.find((p) => p.enabled && p.health === m.health)
    const attentionPolicies = needsAttention(m.health)
        ? m.policies.filter((p) => p !== worst && p.enabled && needsAttention(p.health)).length
        : 0
    if (!worst && overdue.length > 0) {
        const first = overdue[0]!
        const reason = maintenanceReason(first.kind, first.name, first.last_success_at, now)
        const others = overdue.length - 1 + attentionPolicies
        return others > 0 ? t('dashboard.fleet.reason.andMore', { reason, n: others }, others) : reason
    }
    if (m.policies.length === 0) return t('dashboard.fleet.reason.noPolicies')
    const policy = worst ?? m.policies[0]!
    const reason = policyReason(policy, now)
    if (!reason) return null
    const others = attentionPolicies + (needsAttention(m.health) ? overdue.length : 0)
    const named = m.policies.length > 1 ? t('dashboard.fleet.reason.ofPolicy', { policy: policy.name, reason }) : reason
    return others > 0 ? t('dashboard.fleet.reason.andMore', { reason: named, n: others }, others) : named
}

/** Why the server's own backup needs attention, null when it does not. */
export function serverBackupReason(s: ServerBackupHealth, now: number = Date.now()): string | null {
    const { t } = i18n.global
    switch (s.health) {
        case 'failing':
            return t('dashboard.fleet.reason.serverBackupFailed')
        case 'stale':
            return s.last_success_at
                ? t('dashboard.fleet.reason.serverBackupOverdueFor', { span: spanSince(s.last_success_at, now) })
                : t('dashboard.fleet.reason.serverBackupOverdueNever')
        default:
            return null
    }
}

export interface AttentionItem {
    key: string
    /**
     * The machine of the policy, or the one that runs the destination's
     * maintenance; null for maintenance without a maintenance agent.
     */
    machine: MachineHealth | null
    /** The policy, null for a destination's overdue maintenance. */
    policy: PolicyHealth | null
    /** The overdue retention or check of a destination, null for a policy. */
    maintenance: { destination: DestinationHealth; kind: MaintenanceKind } | null
    /** The server's own backup, failing or overdue; null for anything else. */
    serverBackup: ServerBackupHealth | null
    status: Status
    reason: string
    /** When the trouble began, for a tooltip; null when unknown. */
    since: string | null
    /** The latest finished backup, or the failed restore test, to open; null when none. */
    jobId: string | null
    /** The one failing destination of a partial success or restore test, to open. */
    destinationId: string | null
}

/**
 * Every enabled policy that needs attention, every overdue retention or
 * integrity check of a destination and the server's own backup when it
 * failed or is overdue, worst first, oldest trouble first.
 */
export function attentionItems(
    machines: MachineHealth[],
    now: number = Date.now(),
    destinations: DestinationHealth[] = [],
    serverBackup: ServerBackupHealth | null = null,
): AttentionItem[] {
    const items: AttentionItem[] = []
    const serverReason = serverBackup ? serverBackupReason(serverBackup, now) : null
    if (serverBackup && serverReason) {
        items.push({
            key: 'server-backup',
            machine: null,
            policy: null,
            maintenance: null,
            serverBackup,
            status: serverBackup.health,
            reason: serverReason,
            since: serverBackup.last_success_at,
            jobId: serverBackup.health === 'failing' && serverBackup.last_job_id ? serverBackup.last_job_id : null,
            destinationId: null,
        })
    }
    for (const destination of destinations) {
        for (const kind of ['retention', 'check'] as const) {
            const m = destination[kind]
            if (!m?.overdue) continue
            items.push({
                key: `${destination.destination_id}:${kind}`,
                machine: machines.find((x) => x.agent_id === destination.agent_id) ?? null,
                policy: null,
                maintenance: { destination, kind },
                serverBackup: null,
                status: 'stale',
                reason: maintenanceReason(kind, destination.name, m.last_success_at, now),
                since: m.last_success_at ?? m.stale_since,
                jobId: null,
                destinationId: destination.destination_id,
            })
        }
    }
    for (const machine of machines) {
        for (const policy of machine.policies) {
            if (!policy.enabled || !needsAttention(policy.health)) continue
            const failing = policy.failing_destinations
            const restoreTest = failedRestoreTest(policy)
            const since = policy.health === 'stale'
                ? policy.last_success_at ?? policy.created_at
                : toReview(policy)?.created_at ?? restoreTest?.at ?? failing[0]?.since ?? policy.last_job?.ended_at ?? null
            items.push({
                key: `${machine.agent_id}:${policy.policy_id}`,
                machine,
                policy,
                maintenance: null,
                serverBackup: null,
                status: policy.health,
                reason: policyReason(policy, now) ?? '',
                since,
                jobId: policy.health === 'stale' ? null : restoreTest ? restoreTest.job_id : policy.last_job?.id ?? null,
                destinationId: restoreTest?.destination_id
                    ?? (policy.health === 'warning' && failing.length === 1 ? failing[0]!.destination_id : null),
            })
        }
    }
    const time = (s: string | null) => (s ? new Date(s).getTime() : Infinity)
    return items.sort((a, b) => RANK[a.status] - RANK[b.status] || time(a.since) - time(b.since))
}

/** The status of one day of a sparkline: its worst outcome, null without backups. */
export function dayStatus(day: HealthDay): Status | null {
    if (day.failed - day.partial > 0) return 'failing'
    if (day.partial > 0) return 'warning'
    if (day.succeeded > 0) return 'healthy'
    return null
}

/** Read-out of a sparkline: "Last 14 days: 12 good, 1 partial, 1 failed". */
export function daysSummary(days: HealthDay[]): string {
    const good = days.reduce((s, d) => s + d.succeeded, 0)
    const partial = days.reduce((s, d) => s + d.partial, 0)
    const failed = days.reduce((s, d) => s + d.failed, 0) - partial
    return i18n.global.t('dashboard.fleet.sparkline', { days: days.length, good, partial, failed })
}
