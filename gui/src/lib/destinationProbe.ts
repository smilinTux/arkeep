import type { Destination, DestinationProbeRecord, ProbeCheck, ProbeResult, ProbeStatus } from '@/types'

// The rows of a probe result, in the order they are shown. versionDelete is
// only present on a versioned S3 bucket.
export type ProbeRowKey = 'reachable' | 'list' | 'read' | 'write' | 'delete' | 'versionDelete'

export interface ProbeRow {
  key: ProbeRowKey
  check: ProbeCheck
}

export function probeRows(result: ProbeResult): ProbeRow[] {
  const rows: ProbeRow[] = [
    { key: 'reachable', check: result.reachable },
    { key: 'list', check: result.list },
    { key: 'read', check: result.read },
    { key: 'write', check: result.write },
    { key: 'delete', check: result.delete },
  ]
  if (result.version_delete) rows.push({ key: 'versionDelete', check: result.version_delete })
  return rows
}

// statusClass colours a check's badge.
export function probeStatusClass(status: ProbeStatus): string {
  switch (status) {
    case 'allowed':
      return 'border-emerald-500/40 text-emerald-600 dark:text-emerald-400'
    case 'denied':
      return 'border-destructive/40 text-destructive'
    case 'failed':
      return 'border-amber-500/40 text-amber-600 dark:text-amber-400'
    default:
      return 'text-muted-foreground'
  }
}

// A warning is an i18n key under destinationProbe.warnings, with its
// parameters.
export interface ProbeWarning {
  key: 'cannotWrite' | 'appendOnlyCanDelete' | 'versionsDeletable' | 'leftBehind'
  params?: Record<string, string>
}

// probeWarnings says what a probe result means for backups to this
// destination, worst first.
export function probeWarnings(result: ProbeResult, destination: Pick<Destination, 'append_only'>): ProbeWarning[] {
  const out: ProbeWarning[] = []
  if (result.reachable.status === 'allowed' && (result.write.status === 'denied' || result.write.status === 'failed')) {
    out.push({ key: 'cannotWrite' })
  }
  const canDelete = result.delete.status === 'allowed'
  if (destination.append_only && canDelete) {
    out.push({ key: 'appendOnlyCanDelete' })
  }
  if (result.versioning === 'enabled' && result.version_delete?.status === 'allowed') {
    out.push({ key: 'versionsDeletable' })
  }
  if (result.left_behind?.length) {
    out.push({ key: 'leftBehind', params: { objects: result.left_behind.join(', ') } })
  }
  return out
}

// isStale reports that what the probe tested changed since it ran: the
// destination's type, its config or the credentials of the probed role. The
// server decides (other writes to the destination, such as a rename or the
// other role's probe, do not count), so a record without the flag, such as
// the one a probe just returned, is current.
export function isStale(record: Pick<DestinationProbeRecord, 'stale'>): boolean {
  return record.stale === true
}

// The roles in the order they are shown.
export function orderedRoles(results: Record<string, DestinationProbeRecord> | undefined): string[] {
  const order = ['backup', 'maintenance']
  return Object.keys(results ?? {}).sort((a, b) => {
    const ia = order.indexOf(a)
    const ib = order.indexOf(b)
    return (ia < 0 ? order.length : ia) - (ib < 0 ? order.length : ib) || a.localeCompare(b)
  })
}
