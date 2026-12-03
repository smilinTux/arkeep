import { ref } from 'vue'

/**
 * Shared state of the command palette and the keyboard shortcuts dialog, so
 * the header button, the key handler and the palette's own actions open the
 * same dialogs.
 */
const paletteOpen = ref(false)
const shortcutsOpen = ref(false)

export type RecentKind = 'page' | 'agent' | 'policy' | 'destination' | 'snapshot' | 'job'

/** An object opened from the palette, offered again under "Recent". */
export interface RecentEntry {
    id: string
    kind: RecentKind
    label: string
    hint?: string
    /** Route path it opened. */
    to: string
}

export const RECENT_STORAGE_KEY = 'arkeep:palette-recent'
export const MAX_RECENT = 5

function isRecentEntry(value: unknown): value is RecentEntry {
    const v = value as RecentEntry
    return typeof v === 'object' && v !== null && typeof v.id === 'string' && typeof v.kind === 'string'
        && typeof v.label === 'string' && typeof v.to === 'string'
}

/** The recent entries, newest first. Storage can be unavailable: then there are none. */
export function readRecent(): RecentEntry[] {
    try {
        const raw = window.localStorage.getItem(RECENT_STORAGE_KEY)
        const parsed: unknown = raw ? JSON.parse(raw) : []
        return Array.isArray(parsed) ? parsed.filter(isRecentEntry).slice(0, MAX_RECENT) : []
    } catch {
        return []
    }
}

/** Puts entry first in the recent list, without duplicates. Best effort. */
export function rememberRecent(entry: RecentEntry): RecentEntry[] {
    const next = [entry, ...readRecent().filter((e) => e.id !== entry.id)].slice(0, MAX_RECENT)
    try {
        window.localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify(next))
    } catch {
        // Remembering is a convenience; private windows may refuse it.
    }
    return next
}

export function useCommandPalette() {
    return {
        paletteOpen,
        shortcutsOpen,
        openPalette: () => {
            shortcutsOpen.value = false
            paletteOpen.value = true
        },
        openShortcuts: () => {
            paletteOpen.value = false
            shortcutsOpen.value = true
        },
    }
}
