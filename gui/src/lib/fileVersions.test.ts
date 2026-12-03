import { describe, expect, it } from 'vitest'
import type { FileVersion } from '@/types'
import { groupOf, groupVersions, newestOf, sameVersion } from './fileVersions'

function v(id: string, day: number, size?: number, mtime = `m${size}`): FileVersion {
  return {
    snapshot_id: id,
    restic_snapshot_id: `${id}0000000`,
    created_at: `2026-11-${String(day).padStart(2, '0')}T02:00:00Z`,
    present: size !== undefined,
    type: size !== undefined ? 'file' : undefined,
    size: size ?? 0,
    mtime: size !== undefined ? mtime : undefined,
  }
}

describe('sameVersion', () => {
  it('compares type, size and modification time', () => {
    expect(sameVersion(v('a', 1, 10), v('b', 2, 10))).toBe(true)
    expect(sameVersion(v('a', 1, 10), v('b', 2, 10, 'later'))).toBe(false)
    expect(sameVersion(v('a', 1, 10), v('b', 2, 11, 'm10'))).toBe(false)
    expect(sameVersion(v('a', 1), v('b', 2))).toBe(true)
    expect(sameVersion(v('a', 1, 10), v('b', 2))).toBe(false)
  })
})

describe('groupVersions', () => {
  // Newest first, as the API sends them.
  const history = [
    v('s8', 8, 140),
    v('s7', 7),
    v('s6', 6, 120),
    v('s5', 5, 120),
    v('s4', 4, 120),
    v('s3', 3, 100),
    v('s2', 2),
    v('s1', 1),
  ]

  it('collapses unchanged snapshots and leaves out those before the file existed', () => {
    const groups = groupVersions(history)
    expect(groups.map((g) => [g.change, g.snapshots.map((s) => s.snapshot_id).join(',')])).toEqual([
      ['added', 's3'],
      ['changed', 's4,s5,s6'],
      ['deleted', 's7'],
      ['added', 's8'],
    ])
  })

  it('measures each version against the previous one that existed', () => {
    const groups = groupVersions(history)
    expect(groups.map((g) => g.delta)).toEqual([null, 20, null, 20])
    expect(groups[2]!.size).toBe(0)
  })

  it('is empty when no snapshot holds the file', () => {
    expect(groupVersions([v('s1', 1), v('s2', 2)])).toEqual([])
  })
})

describe('groupOf and newestOf', () => {
  const groups = groupVersions([v('s3', 3, 2), v('s2', 2, 1), v('s1', 1, 1)])

  it('finds the group of a snapshot, else the newest', () => {
    expect(groupOf(groups, 's1')!.key).toBe('s1')
    expect(groupOf(groups, 'gone')!.key).toBe('s3')
    expect(groupOf([], 's1')).toBeUndefined()
  })

  it('restores a version from its newest snapshot', () => {
    expect(newestOf(groups[0]!).snapshot_id).toBe('s2')
  })
})
