import { describe, expect, it } from 'vitest'
import type { DiffChange } from '@/types'
import { countOf, filterChanges, shownSize, sizeDelta } from './snapshotDiff'

const changes: DiffChange[] = [
  { path: '/d/Reports/q4.xlsx', kind: 'added', size_after: 50 },
  { path: '/d/old.md', kind: 'removed', size_before: 20 },
  { path: '/d/reports/report.xlsx', kind: 'modified', size_before: 100, size_after: 140 },
  { path: '/d/far/away.bin', kind: 'modified' },
]

describe('snapshotDiff', () => {
  it('measures what each change did to the size', () => {
    expect(changes.map(sizeDelta)).toEqual([50, -20, 40, undefined])
    expect(changes.map(shownSize)).toEqual([50, 20, 140, undefined])
  })

  it('filters by kind and by path, ignoring case', () => {
    expect(filterChanges(changes, 'modified', '').map((c) => c.path)).toEqual(['/d/reports/report.xlsx', '/d/far/away.bin'])
    expect(filterChanges(changes, 'all', 'REPORTS').map((c) => c.path)).toEqual(['/d/Reports/q4.xlsx', '/d/reports/report.xlsx'])
    expect(filterChanges(changes, 'removed', 'xlsx')).toEqual([])
  })

  it('counts all kinds or one', () => {
    const counts = { added: 3, modified: 2 }
    expect(countOf(counts, 'all')).toBe(5)
    expect(countOf(counts, 'removed')).toBe(0)
  })
})
