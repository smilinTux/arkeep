import { z } from 'zod'
import type { Destination } from '@/types'

// Keep rules beyond the keep counts and the prune settings of a destination:
// restic forget --keep-within*, --keep-tag, and a prune on its own schedule
// with --max-unused. Each rule mirrors shared/retention on the server, which
// stays the authority.

export const RETENTION_WITHIN_FIELDS = [
    'retention_within', 'retention_within_hourly', 'retention_within_daily',
    'retention_within_weekly', 'retention_within_monthly', 'retention_within_yearly',
] as const

export type RetentionWithinField = typeof RETENTION_WITHIN_FIELDS[number]

// DEFAULT_PRUNE_SCHEDULE is offered when a destination starts pruning on its
// own schedule: weekly, Sunday at 04:00, after the default daily sweep.
export const DEFAULT_PRUNE_SCHEDULE = '0 4 * * 0'

// MAX_KEEP_TAGS mirrors maxKeepTags in shared/retention.
export const MAX_KEEP_TAGS = 20

// A restic duration: years, months, days and hours in this order, e.g. 30d.
const DURATION_RE = /^(?:([0-9]{1,5})y)?(?:([0-9]{1,5})m)?(?:([0-9]{1,5})d)?(?:([0-9]{1,5})h)?$/
// A tag restic reads as one tag: no comma, no space, not a flag.
const KEEP_TAG_RE = /^[A-Za-z0-9][A-Za-z0-9._:@+=-]{0,254}$/
// restic prune --max-unused: a whole percentage, a size, or "unlimited".
const MAX_UNUSED_RE = /^(?:unlimited|(?:100|[0-9]{1,2})%|[0-9]{1,15}[kKmMgGtT]?)$/

// isRetentionDuration reports whether s is a restic duration longer than zero.
export function isRetentionDuration(s: string): boolean {
    const m = DURATION_RE.exec(s)
    return s !== '' && m !== null && m.slice(1).some((n) => n !== undefined && Number(n) > 0)
}

export function isMaxUnused(s: string): boolean {
    return s === '' || MAX_UNUSED_RE.test(s)
}

// parseKeepTags splits the keep tags field on commas and white space.
export function parseKeepTags(text: string): string[] {
    return text.split(/[\s,]+/).filter((tag) => tag !== '')
}

// The form fields, spread into the destination form's values and schema.
export function retentionOptionsDefaults() {
    return {
        retention_within: '',
        retention_within_hourly: '',
        retention_within_daily: '',
        retention_within_weekly: '',
        retention_within_monthly: '',
        retention_within_yearly: '',
        // Comma or space separated in the form, a list in the API.
        retention_keep_tags: '',
        // Off: prune with every retention run, as before.
        prune_separate: false,
        prune_schedule: DEFAULT_PRUNE_SCHEDULE,
        prune_max_unused: '',
    }
}

export type RetentionOptionsValues = ReturnType<typeof retentionOptionsDefaults>

export const retentionOptionsSchema = {
    retention_within: z.string(),
    retention_within_hourly: z.string(),
    retention_within_daily: z.string(),
    retention_within_weekly: z.string(),
    retention_within_monthly: z.string(),
    retention_within_yearly: z.string(),
    retention_keep_tags: z.string(),
    prune_separate: z.boolean(),
    prune_schedule: z.string(),
    prune_max_unused: z.string(),
}

export function retentionOptionsFromDestination(dest: Destination): RetentionOptionsValues {
    return {
        retention_within: dest.retention_within ?? '',
        retention_within_hourly: dest.retention_within_hourly ?? '',
        retention_within_daily: dest.retention_within_daily ?? '',
        retention_within_weekly: dest.retention_within_weekly ?? '',
        retention_within_monthly: dest.retention_within_monthly ?? '',
        retention_within_yearly: dest.retention_within_yearly ?? '',
        retention_keep_tags: (dest.retention_keep_tags ?? []).join(', '),
        prune_separate: !!dest.prune_schedule,
        prune_schedule: dest.prune_schedule || DEFAULT_PRUNE_SCHEDULE,
        prune_max_unused: dest.prune_max_unused ?? '',
    }
}

// retentionOptionsBody is what the create and update requests send.
export function retentionOptionsBody(v: RetentionOptionsValues) {
    return {
        retention_within: v.retention_within.trim(),
        retention_within_hourly: v.retention_within_hourly.trim(),
        retention_within_daily: v.retention_within_daily.trim(),
        retention_within_weekly: v.retention_within_weekly.trim(),
        retention_within_monthly: v.retention_within_monthly.trim(),
        retention_within_yearly: v.retention_within_yearly.trim(),
        retention_keep_tags: parseKeepTags(v.retention_keep_tags),
        prune_schedule: v.prune_separate ? v.prune_schedule.trim() : '',
        prune_max_unused: v.prune_max_unused.trim(),
    }
}

// hasWithinRule reports whether a keep-within rule is set: it keeps
// snapshots on its own, like a keep count. A keep tag alone does not.
export function hasWithinRule(v: RetentionOptionsValues): boolean {
    return RETENTION_WITHIN_FIELDS.some((f) => v[f].trim() !== '')
}

export type RetentionOptionsIssueKey =
    | 'invalidDuration' | 'invalidKeepTag' | 'tooManyKeepTags' | 'invalidMaxUnused' | 'pruneScheduleRequired'

// retentionOptionsIssues returns the invalid fields of v and why, as message
// keys under retentionOptions.validation.
export function retentionOptionsIssues(v: RetentionOptionsValues): { field: string; key: RetentionOptionsIssueKey }[] {
    const issues: { field: string; key: RetentionOptionsIssueKey }[] = []
    for (const f of RETENTION_WITHIN_FIELDS) {
        const value = v[f].trim()
        if (value !== '' && !isRetentionDuration(value)) issues.push({ field: f, key: 'invalidDuration' })
    }
    const tags = parseKeepTags(v.retention_keep_tags)
    if (tags.some((tag) => !KEEP_TAG_RE.test(tag)) || new Set(tags).size !== tags.length) {
        issues.push({ field: 'retention_keep_tags', key: 'invalidKeepTag' })
    } else if (tags.length > MAX_KEEP_TAGS) {
        issues.push({ field: 'retention_keep_tags', key: 'tooManyKeepTags' })
    }
    if (!isMaxUnused(v.prune_max_unused.trim())) issues.push({ field: 'prune_max_unused', key: 'invalidMaxUnused' })
    if (v.prune_separate && !v.prune_schedule.trim()) issues.push({ field: 'prune_schedule', key: 'pruneScheduleRequired' })
    return issues
}

// usesRetentionOptions reports whether dest uses any of these settings.
export function usesRetentionOptions(dest: Destination): boolean {
    return RETENTION_WITHIN_FIELDS.some((f) => !!dest[f]) || (dest.retention_keep_tags ?? []).length > 0 ||
        !!dest.prune_schedule || !!dest.prune_max_unused
}
