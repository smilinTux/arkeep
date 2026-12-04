/**
 * Live progress of running jobs: turns the figures restic reports into what
 * the GUI shows (share done, transfer rate, time left, the file being read,
 * the destination being written).
 *
 * Two sources feed it. The job page follows the job's own log stream
 * (job:<id>), which carries every restic event. Lists follow the job.progress
 * messages of the changes topic (useJobProgress), at most one per second per
 * job, and the progress the API returns on running jobs.
 */

import type { CheckProgressEvent, Job, JobProgress, ResticProgressEvent } from '@/types'

/** The phases of restic check, in the order it runs them (#550). */
export const CHECK_PHASES = ['index', 'packs', 'structure', 'data'] as const

/**
 * The JobProgress of a restic or check event, as lists receive it from the
 * server, so the job page and the lists read progress the same way.
 */
export function progressFromEvent(ev: ResticProgressEvent | CheckProgressEvent, now: Date = new Date()): JobProgress {
    if (ev.message_type === 'check_status') {
        return {
            phase: ev.phase,
            percent_done: ev.total > 0 ? Math.min(ev.done / ev.total, 1) : 0,
            bytes_done: 0,
            total_bytes: 0,
            files_done: 0,
            total_files: 0,
            seconds_elapsed: 0,
            updated_at: now.toISOString(),
        }
    }
    return {
        destination_id: ev.destination_id,
        source: ev.source,
        percent_done: ev.percent_done ?? 0,
        bytes_done: ev.bytes_done ?? 0,
        total_bytes: ev.total_bytes ?? 0,
        files_done: ev.files_done ?? 0,
        total_files: ev.total_files ?? 0,
        seconds_elapsed: ev.seconds_elapsed ?? 0,
        seconds_remaining: ev.seconds_remaining,
        ...(ev.upload_estimate ? { upload_estimate: ev.upload_estimate } : {}),
        updated_at: now.toISOString(),
    }
}

/** The average transfer rate so far, in bytes per second; null before restic has timed anything. */
export function averageRate(p: Pick<JobProgress, 'bytes_done' | 'seconds_elapsed'>): number | null {
    if (!p.seconds_elapsed || p.seconds_elapsed <= 0 || !Number.isFinite(p.bytes_done)) return null
    return p.bytes_done / p.seconds_elapsed
}

/**
 * Seconds left: restic's own estimate when it has one, otherwise the bytes
 * left at rate. null when neither is known (restic still scanning, or no
 * rate yet).
 */
export function secondsLeft(
    p: Pick<JobProgress, 'seconds_remaining' | 'bytes_done' | 'total_bytes'> & { percent_done?: number },
    rate: number | null = null,
): number | null {
    // Both estimates are about reading; once everything is read, restic
    // reports nothing about the upload still running (see backupStage).
    if ((p.percent_done ?? 0) >= 1 || (p.total_bytes > 0 && p.bytes_done >= p.total_bytes)) return null
    if (p.seconds_remaining && p.seconds_remaining > 0) return p.seconds_remaining
    if (rate && rate > 0 && p.total_bytes > p.bytes_done) return (p.total_bytes - p.bytes_done) / rate
    return null
}

/**
 * A meter of the current transfer rate, from successive byte counts: an
 * exponentially weighted average, so a short stall or burst moves it without
 * making it jump. Samples closer than minIntervalMs to the last one counted
 * are ignored (restic reports several times a second), and a byte count that
 * goes down (the next destination starts from zero) starts it over.
 */
export function createRateMeter({ timeConstantMs = 5_000, minIntervalMs = 900 } = {}) {
    let last: { bytes: number; at: number } | null = null
    let rate: number | null = null
    return {
        /** Adds the byte count read at time at (ms) and returns the current rate in bytes per second, or null while unknown. */
        push(bytes: number, at: number): number | null {
            if (!last || bytes < last.bytes) {
                last = { bytes, at }
                rate = null
                return rate
            }
            const dt = at - last.at
            if (dt < minIntervalMs) return rate
            const instant = ((bytes - last.bytes) / dt) * 1_000
            const weight = 1 - Math.exp(-dt / timeConstantMs)
            rate = rate === null ? instant : rate + weight * (instant - rate)
            last = { bytes, at }
            return rate
        },
        reset() {
            last = null
            rate = null
        },
    }
}

/**
 * The destination a running backup is writing to: the one its last progress
 * names, or (for an agent that does not name it, or once that one has its
 * result) the first destination without a result yet: destinations are
 * written one after the other, in order.
 */
export function currentDestinationId(job: Pick<Job, 'destinations'>, progress?: { destination_id?: string } | null): string | null {
    const open = job.destinations?.filter((d) => d.status === 'pending' || d.status === 'running') ?? []
    // The progress may still name a destination whose result just arrived.
    const named = open.find((d) => d.destination_id === progress?.destination_id)
    return (named ?? open[0])?.destination_id ?? null
}

/**
 * The stage of a backup to one destination, from its progress:
 *
 * - counting: restic is still counting the files to back up, so the share
 *   done means little yet;
 * - reading: restic reads, splits and deduplicates the files; its byte
 *   counts and percent_done measure this;
 * - finishing: everything is read, but the job is not over. restic still
 *   uploads the data it read (slowly with an upload limit) and then saves the
 *   snapshot. It reports no progress for that, so neither a share done nor
 *   a time left can be given, except the agent's estimate of a throttled
 *   upload (see finishingUpload).
 */
export type BackupStage = 'counting' | 'reading' | 'finishing'

export function backupStage(p: Pick<JobProgress, 'percent_done' | 'bytes_done' | 'total_bytes' | 'total_files'>): BackupStage {
    if (p.percent_done >= 1 || (p.total_bytes > 0 && p.bytes_done >= p.total_bytes)) return 'finishing'
    if (p.total_files === 0) return 'counting'
    return 'reading'
}

/**
 * The share of a running backup to show, in percent: restic's share read, but
 * never 100 while the job runs (the upload and the snapshot are still to
 * come, see backupStage). null in the finishing stage, which has no share.
 */
export function runningPercent(p: Pick<JobProgress, 'percent_done' | 'bytes_done' | 'total_bytes' | 'total_files'>): number | null {
    if (backupStage(p) === 'finishing') return null
    const percent = Number.isFinite(p.percent_done) ? p.percent_done * 100 : 0
    return Math.min(Math.max(percent, 0), 99)
}

/**
 * The upload still running in the finishing stage of a backup with an upload
 * limit, as the agent estimates it: bytes uploaded of the bytes to upload,
 * the rate (the limit) and the time left. null outside the finishing stage,
 * without an estimate (no limit, older agent), and once the estimate has
 * caught up: restic may still be uploading slower than the limit, or saving
 * the snapshot, and nothing more can be said about it.
 */
export function finishingUpload(p: Pick<JobProgress, 'percent_done' | 'bytes_done' | 'total_bytes' | 'total_files' | 'upload_estimate'>):
    { done: number; total: number; rate: number; secondsLeft: number } | null {
    const est = p.upload_estimate
    if (!est || backupStage(p) !== 'finishing') return null
    if (!(est.total_bytes > 0) || !(est.limit_bytes_per_second > 0) || est.bytes_done >= est.total_bytes) return null
    return {
        done: Math.max(est.bytes_done, 0),
        total: est.total_bytes,
        rate: est.limit_bytes_per_second,
        secondsLeft: Math.max(est.seconds_remaining, 1),
    }
}

/**
 * The upload of a backup with an upload limit while restic still reads, as
 * the agent estimates it: bytes sent of the bytes read so far to upload, the
 * rate (the limit) and the time the backlog needs. With a limit restic reads
 * about as fast as it uploads, so this is mostly the few packs it reads
 * ahead. null outside the reading stage and without an estimate (no limit,
 * older agent).
 */
export function readingUpload(p: Pick<JobProgress, 'percent_done' | 'bytes_done' | 'total_bytes' | 'total_files' | 'upload_estimate'>):
    { done: number; total: number; rate: number; backlogSeconds: number } | null {
    const est = p.upload_estimate
    if (!est || backupStage(p) !== 'reading') return null
    if (!(est.total_bytes > 0) || !(est.limit_bytes_per_second > 0)) return null
    return {
        done: Math.min(Math.max(est.bytes_done, 0), est.total_bytes),
        total: est.total_bytes,
        rate: est.limit_bytes_per_second,
        backlogSeconds: Math.max(est.seconds_remaining, 0),
    }
}

/**
 * Seconds left of a backup that reads with an upload limit: restic's time
 * left of the reading, plus the backlog it will still have to upload once
 * everything is read (see readingUpload). null when restic has no time left
 * yet, and for a command backup: restic knows no total for a command's
 * output, so its time left means nothing.
 */
export function readingSecondsLeft(
    p: Pick<JobProgress, 'percent_done' | 'bytes_done' | 'total_bytes' | 'total_files' | 'seconds_remaining' | 'upload_estimate'>,
    rate: number | null = null,
): number | null {
    const upload = readingUpload(p)
    if (!upload || !(p.total_bytes > 0)) return null
    const left = secondsLeft(p, rate)
    return left === null ? null : left + upload.backlogSeconds
}

/**
 * A percentage as the whole number shown: rounded down, so 100% only shows
 * once done, after a tolerance for floating point (0.58 * 100 is 57.99...).
 */
export function wholePercent(percent: number): number {
    return Math.floor(percent + 1e-6)
}

/** A file path split into its folder (with the trailing separator) and its name, to show the name in full and truncate the folder. */
export function splitPath(path: string): { dir: string; name: string } {
    const i = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'))
    if (i < 0 || i === path.length - 1) return { dir: '', name: path }
    return { dir: path.slice(0, i + 1), name: path.slice(i + 1) }
}
