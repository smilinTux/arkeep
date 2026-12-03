/**
 * fileVersions turns a file's history (one entry per snapshot) into the
 * versions a person cares about: consecutive snapshots that hold the same
 * file collapse into one version.
 *
 * Restic records no content hash in a listing, so two snapshots hold the same
 * version when the file has the same type, size and modification time, the
 * test restic itself uses to skip unchanged files during a backup.
 */
import type { FileVersion } from '@/types'

/** How a version came about: the file appeared, changed, or was deleted. */
export type VersionChange = 'added' | 'changed' | 'deleted'

export interface VersionGroup {
  /** Stable key: the snapshot ID of the oldest snapshot in the group. */
  key: string
  present: boolean
  change: VersionChange
  type?: string
  size: number
  mtime?: string
  /** Size change from the previous version of the file; null for the first. */
  delta: number | null
  /** The snapshots that hold this version, oldest first. */
  snapshots: FileVersion[]
}

export function sameVersion(a: FileVersion, b: FileVersion): boolean {
  if (!a.present || !b.present) return a.present === b.present
  return a.type === b.type && a.size === b.size && a.mtime === b.mtime
}

/**
 * groupVersions groups a history (in any order) into versions, oldest first.
 * Snapshots taken before the file first appears are left out: the file did
 * not exist yet.
 */
export function groupVersions(items: FileVersion[]): VersionGroup[] {
  const asc = [...items].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))
  const groups: VersionGroup[] = []
  let lastSize: number | null = null
  for (const v of asc) {
    const cur = groups.at(-1)
    if (cur && sameVersion(cur.snapshots.at(-1)!, v)) {
      cur.snapshots.push(v)
      continue
    }
    if (!cur && !v.present) continue
    groups.push({
      key: v.snapshot_id,
      present: v.present,
      change: !v.present ? 'deleted' : cur?.present ? 'changed' : 'added',
      type: v.type,
      size: v.present ? v.size : 0,
      mtime: v.mtime,
      delta: v.present && lastSize !== null ? v.size - lastSize : null,
      snapshots: [v],
    })
    if (v.present) lastSize = v.size
  }
  return groups
}

/** The group that holds snapshotId, else the newest group. */
export function groupOf(groups: VersionGroup[], snapshotId: string): VersionGroup | undefined {
  return groups.find((g) => g.snapshots.some((s) => s.snapshot_id === snapshotId)) ?? groups.at(-1)
}

/** The newest snapshot of a group: the one to restore or download it from. */
export function newestOf(group: VersionGroup): FileVersion {
  return group.snapshots.at(-1)!
}
