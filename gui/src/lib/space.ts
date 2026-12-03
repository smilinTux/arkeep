// Helpers for the space figures of destinations and policies: ratios,
// percentages and the growth projection, kept out of the components so they
// can be tested on their own.
import { i18n } from '@/i18n'
import { EMPTY_VALUE } from '@/lib/format'
import type { SizeSample, SpaceGrowth } from '@/types'

const DAY_MS = 24 * 60 * 60 * 1000

/** The windows a reader can pick, in days. */
export const SPACE_WINDOWS = [30, 90, 365] as const

/** How far ahead the growth projection reaches, in days. */
export const PROJECTION_DAYS = [30, 90] as const

/** A ratio such as 4.2x, or the empty value when unknown (0). */
export function formatRatio(ratio: number | null | undefined): string {
    if (!ratio || !Number.isFinite(ratio) || ratio <= 0) return EMPTY_VALUE
    const digits = ratio >= 10 ? 0 : 1
    const n = new Intl.NumberFormat(i18n.global.locale.value, { maximumFractionDigits: digits, minimumFractionDigits: digits }).format(ratio)
    return `${n}×`
}

/** A fraction as a whole percentage, "76%". */
export function formatPercent(fraction: number): string {
    return new Intl.NumberFormat(i18n.global.locale.value, { style: 'percent', maximumFractionDigits: 0 }).format(fraction)
}

/**
 * The share of the logical size that deduplication and compression saved:
 * 1 - stored / logical, or null when either is unknown. Never below 0: a
 * repository can be larger than its snapshots (unpruned data, metadata).
 */
export function savedFraction(logical: number, stored: number): number | null {
    if (logical <= 0 || stored <= 0) return null
    return Math.max(0, 1 - stored / logical)
}

/** The size after days at the growth rate, never below 0. */
export function projectSize(current: number, growth: SpaceGrowth | null, days: number): number | null {
    if (!growth) return null
    return Math.max(0, Math.round(current + growth.bytes_per_day * days))
}

export interface GrowthPoint {
    t: number // ms since epoch
    stored?: number
    projected?: number
}

/**
 * The points of the size chart: the size history, then a projection from the
 * newest size horizonDays ahead. The newest point carries both values so the
 * dashed projection starts where the history ends.
 */
export function growthPoints(history: SizeSample[], current: number, growth: SpaceGrowth | null, horizonDays: number, now = Date.now()): GrowthPoint[] {
    const points: GrowthPoint[] = history.map(s => ({ t: Date.parse(s.at), stored: s.size_bytes }))
    if (points.length === 0 && current > 0) points.push({ t: now, stored: current })
    const last = points[points.length - 1]
    if (!last || !growth) return points
    last.projected = last.stored
    const end = last.t + horizonDays * DAY_MS
    points.push({ t: end, projected: Math.max(0, Math.round((last.stored ?? 0) + growth.bytes_per_day * horizonDays)) })
    return points
}
