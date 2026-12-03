/**
 * Path helpers for the snapshot file browser. Paths are as restic lists them
 * inside a snapshot: absolute, with forward slashes, Windows drives as /C/...
 */

import { i18n } from '@/i18n'
import type { SnapshotFileEntry } from '@/types'

/** The last segment of a path ("photos" for /home/ana/photos). "/" stays "/". */
export function baseName(path: string): string {
    const trimmed = path.replace(/\/+$/, '')
    return trimmed.slice(trimmed.lastIndexOf('/') + 1) || '/'
}

/** The parent directory of a path; the root is its own parent. */
export function parentDir(path: string): string {
    const trimmed = path.replace(/\/+$/, '')
    const i = trimmed.lastIndexOf('/')
    return i <= 0 ? '/' : trimmed.slice(0, i)
}

function segments(path: string): string[] {
    return path.split('/').filter(Boolean)
}

/**
 * The deepest directory that holds every path, where the browser opens. One
 * path is returned as it is (it may be a file: the caller falls back to its
 * parent when listing it yields nothing). No paths give the root.
 */
export function commonDir(paths: string[]): string {
    if (paths.length === 0) return '/'
    let common = segments(paths[0]!)
    for (const p of paths.slice(1)) {
        const s = segments(p)
        let i = 0
        while (i < common.length && i < s.length && common[i] === s[i]) i++
        common = common.slice(0, i)
    }
    return '/' + common.join('/')
}

export interface PathCrumb {
    /** Display name; the root is "/". */
    name: string
    path: string
}

/** Breadcrumbs from the root to path: /, home, ana, photos. */
export function pathCrumbs(path: string): PathCrumb[] {
    const crumbs: PathCrumb[] = [{ name: '/', path: '/' }]
    let acc = ''
    for (const s of segments(path)) {
        acc += '/' + s
        crumbs.push({ name: s, path: acc })
    }
    return crumbs
}

// One collator per locale: natural order (file-2 before file-10), and case
// and accents compared loosely, as file managers do.
const collators = new Map<string, Intl.Collator>()

function collator(): Intl.Collator {
    const loc = i18n.global.locale.value
    let c = collators.get(loc)
    if (!c) {
        c = new Intl.Collator(loc, { numeric: true, sensitivity: 'base' })
        collators.set(loc, c)
    }
    return c
}

/** Natural order of two names in the UI locale. */
export function compareNames(a: string, b: string): number {
    return collator().compare(a, b) || (a < b ? -1 : a > b ? 1 : 0)
}

/** Folders first, then files, each in natural order. */
export function sortEntries(entries: SnapshotFileEntry[]): SnapshotFileEntry[] {
    return [...entries].sort((a, b) => {
        if (a.type !== b.type) return a.type === 'dir' ? -1 : 1
        return compareNames(baseName(a.path), baseName(b.path))
    })
}

/** Whether an entry's name contains the filter text, ignoring case. */
export function nameMatches(path: string, filter: string): boolean {
    const f = filter.trim().toLocaleLowerCase()
    return f === '' || baseName(path).toLocaleLowerCase().includes(f)
}

/**
 * Whether path is selected, directly or through a selected folder above it
 * (selecting a folder restores and downloads everything below it).
 */
export function isPathSelected(path: string, selected: string[]): boolean {
    return selected.some((p) => p === path || isBelow(path, p))
}

/** Whether path lies inside dir (and is not dir itself). */
export function isBelow(path: string, dir: string): boolean {
    const prefix = dir.endsWith('/') ? dir : dir + '/'
    return path !== dir && path.startsWith(prefix)
}
