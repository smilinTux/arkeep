/** The tabs of the policy detail page, in display order. */
export const POLICY_TABS = ['overview', 'snapshots', 'settings', 'activity'] as const

export type PolicyTab = (typeof POLICY_TABS)[number]

export interface PolicySource {
    type: string
    path: string
    label?: string
}

/** A policy's sources from their JSON string; none when it does not parse. */
export function parseSources(raw: unknown): PolicySource[] {
    if (!raw) return []
    try {
        const parsed: unknown = typeof raw === 'string' ? JSON.parse(raw) : raw
        return Array.isArray(parsed) ? (parsed as PolicySource[]) : []
    } catch {
        return []
    }
}

/** A JSON array of strings (exclude patterns); none when it does not parse. */
export function parseStringList(raw: string | null | undefined): string[] {
    if (!raw) return []
    try {
        const parsed: unknown = JSON.parse(raw)
        return Array.isArray(parsed) ? parsed.filter((p): p is string => typeof p === 'string' && p !== '') : []
    } catch {
        return []
    }
}

/** The name of a hook from its JSON string ('' when unnamed), null when there is no hook. */
export function hookName(raw: string | null | undefined): string | null {
    if (!raw) return null
    try {
        const parsed = JSON.parse(raw) as { name?: string; command?: string } | null
        if (!parsed || (!parsed.command && !parsed.name)) return null
        return parsed.name ?? ''
    } catch {
        return null
    }
}
