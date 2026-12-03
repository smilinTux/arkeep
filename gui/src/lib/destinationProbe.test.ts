import { describe, expect, it } from 'vitest'
import type { ProbeResult } from '@/types'
import { isStale, orderedRoles, probeRows, probeWarnings } from './destinationProbe'

const ok = { status: 'allowed' as const }

function result(over: Partial<ProbeResult> = {}): ProbeResult {
  return { backend: 's3', reachable: ok, list: ok, read: ok, write: ok, delete: ok, ...over }
}

describe('destinationProbe', () => {
  it('shows the stored versions row only when the probe tested it', () => {
    expect(probeRows(result()).map((r) => r.key)).toEqual(['reachable', 'list', 'read', 'write', 'delete'])
    expect(probeRows(result({ version_delete: { status: 'denied' } })).map((r) => r.key)).toContain('versionDelete')
  })

  it('warns about what the key can and cannot do', () => {
    expect(probeWarnings(result(), { append_only: false })).toEqual([])
    expect(probeWarnings(result({ write: { status: 'denied' } }), { append_only: false }).map((w) => w.key)).toEqual(['cannotWrite'])
    expect(probeWarnings(result(), { append_only: true }).map((w) => w.key)).toEqual(['appendOnlyCanDelete'])
    expect(probeWarnings(result({ delete: { status: 'denied' } }), { append_only: true })).toEqual([])
    expect(probeWarnings(result({ versioning: 'enabled', version_delete: ok }), { append_only: false }).map((w) => w.key))
      .toEqual(['versionsDeletable'])
    expect(probeWarnings(result({ versioning: 'enabled', version_delete: { status: 'denied' } }), { append_only: false })).toEqual([])
    expect(probeWarnings(result({ left_behind: ['.arkeep-probe/a', '.arkeep-probe/b'] }), { append_only: false }))
      .toEqual([{ key: 'leftBehind', params: { objects: '.arkeep-probe/a, .arkeep-probe/b' } }])
  })

  it('does not blame the key for an unreachable destination', () => {
    const unreachable = result({ reachable: { status: 'failed' }, write: { status: 'skipped' }, delete: { status: 'skipped' } })
    expect(probeWarnings(unreachable, { append_only: true })).toEqual([])
  })

  it('marks a probe older than the last edit as stale', () => {
    const record = { agent_id: 'a1', agent_name: 'icarus', probed_at: '2026-12-01T10:00:00Z', result: result() }
    expect(isStale(record, { updated_at: '2026-12-01T09:00:00Z' })).toBe(false)
    expect(isStale(record, { updated_at: '2026-12-02T09:00:00Z' })).toBe(true)
  })

  it('orders roles backup first', () => {
    expect(orderedRoles({ maintenance: {} as never, backup: {} as never })).toEqual(['backup', 'maintenance'])
    expect(orderedRoles(undefined)).toEqual([])
  })
})
