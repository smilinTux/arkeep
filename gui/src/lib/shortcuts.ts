/**
 * Keyboard shortcuts of the app shell: one list, read by the key handler
 * (composables/useShortcuts.ts), the help dialog and the command palette, so
 * a shortcut is defined once and always documented.
 *
 * A shortcut is a sequence of keys ("g" then "d") pressed without Ctrl, Alt
 * or Meta, except the palette's Mod+K, where Mod is Cmd on Apple devices and
 * Ctrl elsewhere.
 */

export type ShortcutId =
    | 'palette'
    | 'search'
    | 'help'
    | 'goDashboard'
    | 'goAgents'
    | 'goPolicies'
    | 'goDestinations'
    | 'goSnapshots'
    | 'goJobs'
    | 'goNotifications'

export interface Shortcut {
    id: ShortcutId
    /** Keys as KeyboardEvent.key values; "Mod" is Cmd or Ctrl. */
    keys: readonly string[]
    group: 'general' | 'navigation'
    /** Message key of what it does. */
    label: string
    /** Route path it opens, for navigation shortcuts. */
    to?: string
}

export const SHORTCUTS: readonly Shortcut[] = [
    { id: 'palette', keys: ['Mod', 'k'], group: 'general', label: 'shortcuts.palette' },
    { id: 'search', keys: ['/'], group: 'general', label: 'shortcuts.search' },
    { id: 'help', keys: ['?'], group: 'general', label: 'shortcuts.help' },
    { id: 'goDashboard', keys: ['g', 'd'], group: 'navigation', label: 'nav.dashboard', to: '/dashboard' },
    { id: 'goAgents', keys: ['g', 'a'], group: 'navigation', label: 'nav.agents', to: '/agents' },
    { id: 'goPolicies', keys: ['g', 'p'], group: 'navigation', label: 'nav.policies', to: '/policies' },
    { id: 'goDestinations', keys: ['g', 't'], group: 'navigation', label: 'nav.destinations', to: '/destinations' },
    { id: 'goSnapshots', keys: ['g', 's'], group: 'navigation', label: 'nav.snapshots', to: '/snapshots' },
    { id: 'goJobs', keys: ['g', 'j'], group: 'navigation', label: 'nav.jobs', to: '/jobs' },
    { id: 'goNotifications', keys: ['g', 'n'], group: 'navigation', label: 'nav.notifications', to: '/notifications' },
]

/** The shortcut with this id. */
export function shortcut(id: ShortcutId): Shortcut {
    return SHORTCUTS.find((s) => s.id === id)!
}

/** The shortcut that opens a route path, if there is one. */
export function shortcutForPath(path: string): Shortcut | undefined {
    return SHORTCUTS.find((s) => s.to === path)
}

/** True on macOS and iOS, where Mod is the Command key. */
export function isApplePlatform(): boolean {
    if (typeof navigator === 'undefined') return false
    const platform = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform
        ?? navigator.platform
        ?? ''
    return /mac|iphone|ipad|ipod/i.test(platform || navigator.userAgent)
}

/** How a key is printed on a keycap. */
export function keyLabel(key: string, apple = isApplePlatform()): string {
    if (key === 'Mod') return apple ? '⌘' : 'Ctrl'
    return key.length === 1 ? key.toUpperCase() : key
}

/**
 * True when a key press goes to something the user types in: a text field,
 * a select, or an editable element. Shortcuts then stay out of the way.
 */
export function isEditableTarget(target: EventTarget | null): boolean {
    if (!(target instanceof HTMLElement)) return false
    if (target.isContentEditable) return true
    const tag = target.tagName
    if (tag === 'TEXTAREA' || tag === 'SELECT') return true
    if (tag !== 'INPUT') return false
    const type = (target as HTMLInputElement).type
    return !['button', 'checkbox', 'radio', 'range', 'reset', 'submit', 'color', 'file', 'image'].includes(type)
}

/** CHORD_TIMEOUT_MS is how long the second key of a sequence ("g" then "d") is awaited. */
export const CHORD_TIMEOUT_MS = 1200

/**
 * createSequenceMatcher follows key presses and reports the sequence they
 * complete. A key that starts a longer sequence is held until the next one;
 * a pause longer than timeoutMs starts over.
 */
export function createSequenceMatcher<Id extends string>(
    sequences: readonly { id: Id; keys: readonly string[] }[],
    timeoutMs = CHORD_TIMEOUT_MS,
) {
    let pending: string[] = []
    let lastAt = 0

    function candidates(prefix: string[]) {
        return sequences.filter((s) => prefix.every((k, i) => s.keys[i] === k))
    }

    return {
        /** Feeds one key; returns the id of the completed sequence, or null. */
        press(key: string, at = Date.now()): Id | null {
            if (pending.length > 0 && at - lastAt > timeoutMs) pending = []
            lastAt = at
            let next = [...pending, key]
            let matches = candidates(next)
            // Not a continuation: the key may start a sequence of its own.
            if (matches.length === 0 && pending.length > 0) {
                next = [key]
                matches = candidates(next)
            }
            const done = matches.find((s) => s.keys.length === next.length)
            if (done) {
                pending = []
                return done.id
            }
            pending = matches.length > 0 ? next : []
            return null
        },
        /** True while a sequence has started and awaits its next key. */
        get pending(): boolean {
            return pending.length > 0
        },
        reset(): void {
            pending = []
        },
    }
}
