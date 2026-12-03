/**
 * Helpers for comparing two snapshots: the kinds of change, their status
 * colours, size deltas and the list filter.
 */
import type { DiffChange, DiffKind } from '@/types'

export const DIFF_KINDS: DiffKind[] = ['added', 'removed', 'modified']

/** Status colour of each kind (lib/status): new is good, gone is loss, changed needs a look. */
export const DIFF_STATUS: Record<DiffKind, 'healthy' | 'failing' | 'warning'> = {
  added: 'healthy',
  removed: 'failing',
  modified: 'warning',
}

/** How much a change grew or shrank the file, when its sizes are known. */
export function sizeDelta(c: DiffChange): number | undefined {
  if (c.kind === 'added') return c.size_after
  if (c.kind === 'removed') return c.size_before === undefined ? undefined : -c.size_before
  if (c.size_before === undefined || c.size_after === undefined) return undefined
  return c.size_after - c.size_before
}

/** The size a change shows: the file as it is after, or as it was before a removal. */
export function shownSize(c: DiffChange): number | undefined {
  return c.kind === 'removed' ? c.size_before : c.size_after
}

/** Changes of one kind (or all) whose path contains text, ignoring case. */
export function filterChanges(changes: DiffChange[], kind: DiffKind | 'all', text: string): DiffChange[] {
  const t = text.trim().toLocaleLowerCase()
  return changes.filter(
    (c) => (kind === 'all' || c.kind === kind) && (t === '' || c.path.toLocaleLowerCase().includes(t)),
  )
}

/** The number of changed files of a kind, or of all kinds. */
export function countOf(counts: Partial<Record<DiffKind, number>>, kind: DiffKind | 'all'): number {
  return kind === 'all' ? DIFF_KINDS.reduce((n, k) => n + (counts[k] ?? 0), 0) : counts[kind] ?? 0
}
