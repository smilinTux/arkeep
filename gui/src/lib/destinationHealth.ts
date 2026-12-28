/**
 * destinationHealth answers "is this destination all right?" for the summary
 * card of its Overview tab: one status (lib/status) and the reason for it, the
 * most serious first. It only reads what the destination itself reports, so a
 * backup that failed on another destination of the same job never counts here.
 */
import { i18n } from '@/i18n'
import type { Status } from '@/lib/status'
import type { Destination } from '@/types'

export interface DestinationHealth {
    status: Status
    /** Short verdict for the badge, "Healthy", "Check failed". */
    label: string
    /** One sentence saying why, and what to do when something is wrong. */
    reason: string
    /** The tab that holds the detail and the fix. */
    tab: 'overview' | 'snapshots' | 'retention' | 'integrity' | 'settings'
}

export function destinationHealth(d: Destination): DestinationHealth {
    const { t } = i18n.global
    const v = (status: Status, key: string, tab: DestinationHealth['tab']): DestinationHealth => ({
        status,
        label: t(`destinationTabs.health.${key}`),
        reason: t(`destinationTabs.health.${key}Reason`),
        tab,
    })

    if (d.maintenance) return v('warning', 'maintenance', 'settings')
    if (!d.enabled) return v('idle', 'disabled', 'settings')
    if (d.external_removal_at) return v('failing', 'externalRemoval', 'snapshots')
    if (d.last_check_status === 'failed') return v('failing', 'checkFailed', 'integrity')
    if (d.retention_needs_review) return v('warning', 'retentionReview', 'retention')
    if (d.check_enabled && !d.retention_agent_id) return v('warning', 'noMaintenanceAgent', 'integrity')
    // The API accepts checks without a schedule: they never run on their own.
    if (d.check_enabled && !d.check_schedule) return v('warning', 'noCheckSchedule', 'integrity')
    if (!d.repo_initialized_at) return v('idle', 'empty', 'overview')
    return v('healthy', 'healthy', 'overview')
}

export interface RetentionRule {
    key: 'last' | 'hourly' | 'daily' | 'weekly' | 'monthly' | 'yearly'
    count: number
}

/** The keep rules of a destination that keep something, in restic's order. */
export function retentionRules(d: Destination): RetentionRule[] {
    const rules: RetentionRule[] = [
        { key: 'last', count: d.retention_last },
        { key: 'hourly', count: d.retention_hourly },
        { key: 'daily', count: d.retention_daily },
        { key: 'weekly', count: d.retention_weekly },
        { key: 'monthly', count: d.retention_monthly },
        { key: 'yearly', count: d.retention_yearly },
    ]
    return rules.filter((r) => r.count > 0)
}
