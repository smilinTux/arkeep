/**
 * Shared utilities for job status display, formatting, and icons.
 * Used by JobsPage, JobDetailPage, and DashboardPage.
 */

import type { Component } from 'vue'
import {
    Ban,
    CircleAlert,
    CircleCheck,
    CircleX,
    Clock,
    Hourglass,
    LoaderCircle,
    PlugZap,
    SkipForward,
} from '@lucide/vue'
import { i18n } from '@/i18n'
import { jobStatus, type Status } from '@/lib/status'
import type { DestinationResults, Job } from '@/types'

// ── Status helpers ────────────────────────────────────────────────────────────

/** The parts of a job (or of a policy's recent run) its outcome is read from. */
export interface JobOutcome {
    status: string
    partial?: boolean
    destination_results?: DestinationResults
}

/** True for a failed job that still succeeded on at least one destination. */
export function isPartial(job: JobOutcome): boolean {
    return job.status === 'failed' && job.partial === true
}

/**
 * Label of a job's outcome: its status, or "Partial" for a partial success
 * (see isPartial).
 */
export function jobOutcomeLabel(job: JobOutcome): string {
    return isPartial(job) ? i18n.global.t('status.partial') : statusLabel(job.status)
}

/**
 * "1 of 2 destinations failed" for a job with destination results and at
 * least one failure, "" otherwise.
 */
export function destinationFailureSummary(job: JobOutcome): string {
    const r = job.destination_results
    if (!r || r.failed === 0) return ''
    return i18n.global.t('jobs.destinationsFailed', { failed: r.failed, total: r.total }, r.total)
}

/**
 * Props for a StatusBadge showing a job status (or that of one destination,
 * hook or tag of a job): the status colour from lib/status, the job's own
 * label and icon, and a spinning icon while it runs. Given a whole job, a
 * partial success shows as "Partial" in the warning colour, with "1 of 2
 * destinations failed" as its tooltip.
 */
export function jobBadge(job: string | JobOutcome): { status: Status; label: string; icon: Component; spin: boolean; title?: string } {
    const outcome = typeof job === 'string' ? { status: job } : job
    const { status } = outcome
    if (isPartial(outcome)) {
        return { status: jobStatus(status, true), label: jobOutcomeLabel(outcome), icon: CircleAlert, spin: false, title: destinationFailureSummary(outcome) || undefined }
    }
    return { status: jobStatus(status), label: statusLabel(status), icon: statusIcon(status), spin: status === 'running' }
}

export function statusLabel(status: string): string {
    const key = `status.${status}`
    const { t, te } = i18n.global
    if (te(key)) return t(key)
    return status.charAt(0).toUpperCase() + status.slice(1)
}

/** Returns the translated label of a job type, or the raw value if unknown. */
export function jobTypeLabel(type: string): string {
    const key = `jobType.${type}`
    const { t, te } = i18n.global
    return te(key) ? t(key) : type
}

/** Returns the Lucide icon component for a given job status. */
export function statusIcon(status: string): Component {
    switch (status) {
        case 'succeeded': return CircleCheck
        case 'running': return LoaderCircle
        case 'failed': return CircleX
        case 'cancelled': return Ban
        case 'interrupted': return PlugZap
        case 'skipped': return SkipForward
        case 'waiting': return Hourglass
        case 'pending':
        default: return Clock
    }
}

/**
 * Restic's percent_done fraction as a 0–100 percentage. Restic divides the
 * bytes read by the bytes its initial scan counted, so files that grow during
 * the backup push it past 1: cap it so the bar never shows more than 100%.
 */
export function progressPercent(percentDone: number | undefined): number {
    if (!Number.isFinite(percentDone)) return 0
    return Math.min(Math.max(percentDone! * 100, 0), 100)
}

/** Translated label of a phase of restic check, from a CheckProgressEvent (#550). */
export function checkPhaseLabel(phase: string): string {
    const { t } = i18n.global
    switch (phase) {
        case 'index': return t('jobDetail.checkPhase.index')
        case 'packs': return t('jobDetail.checkPhase.packs')
        case 'structure': return t('jobDetail.checkPhase.structure')
        case 'data': return t('jobDetail.checkPhase.data')
        default: return t('jobDetail.checkPhase.unknown')
    }
}

/** Share of the items of a check phase done, as a 0-100 percentage; 0 when the total is unknown. */
export function checkPercent(done: number, total: number): number {
    if (total <= 0) return 0
    return Math.min((done / total) * 100, 100)
}

// ── Destination names in job messages ─────────────────────────────────────────

/**
 * destinationNames maps the ID of every destination a job wrote to onto its
 * name, from the job's destination and command source results.
 */
export function destinationNames(job: Pick<Job, 'destinations' | 'command_sources'> | null | undefined): Map<string, string> {
    const names = new Map<string, string>()
    for (const d of [...(job?.destinations ?? []), ...(job?.command_sources ?? [])]) {
        if (d.destination_id && d.destination_name) names.set(d.destination_id, d.destination_name)
    }
    return names
}

/**
 * withDestinationNames writes destination names in place of their IDs in a
 * log line or an error from the agent ("backup to destination 3f2a... failed"
 * becomes "backup to destination usb-disk failed"). IDs it does not know stay.
 */
export function withDestinationNames(message: string, names: Map<string, string>): string {
    let out = message
    for (const [id, name] of names) out = out.split(id).join(name)
    return out
}
