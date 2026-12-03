import { describe, expect, it } from 'vitest'
import { Bell, CircleX } from '@lucide/vue'
import type { Notification } from '@/types'
import {
  collapseRepeats,
  describeNotification,
  humanizeBody,
  notificationLinks,
  parsePayload,
  typeFilter,
  typesOfResource,
  typesOfSeverity,
} from './notifications'

function n(id: string, type: string, payload: Record<string, unknown>, read = false): Notification {
  return { id, type, title: id, body: '', payload: JSON.stringify(payload), read_at: read ? '2026-12-01T00:00:00Z' : null, created_at: '2026-12-01T00:00:00Z' }
}

describe('parsePayload', () => {
  it('reads JSON text and objects, and survives garbage', () => {
    expect(parsePayload({ payload: '{"a":1}' })).toEqual({ a: 1 })
    expect(parsePayload({ payload: { a: 1 } as unknown as string })).toEqual({ a: 1 })
    expect(parsePayload({ payload: 'not json' })).toEqual({})
    expect(parsePayload({ payload: '' })).toEqual({})
  })
})

describe('describeNotification', () => {
  it('maps known types to a severity and an icon', () => {
    const v = describeNotification(n('1', 'job_failure', { job_id: 'j1', policy_id: 'p1', policy_name: 'Web' }))
    expect(v.status).toBe('failing')
    expect(v.icon).toBe(CircleX)
    expect(v.resource).toBe('job')
    expect(v.objectKey).toBe('policy:p1')
    expect(v.objectName).toBe('Web')
  })

  it('maps the staleness and removal events', () => {
    expect(describeNotification(n('1', 'policy_stale', { policy_id: 'p1' })).status).toBe('stale')
    expect(describeNotification(n('1', 'destination_maintenance_stale', { destination_id: 'd1' })).resource).toBe('destination')
    expect(describeNotification(n('1', 'destination_snapshots_vanished', { destination_id: 'd1' })).status).toBe('failing')
    expect(describeNotification(n('1', 'policy_stale_resolved', { policy_id: 'p1' })).status).toBe('healthy')
  })

  it('shows an unknown type as idle and finds its object in the payload', () => {
    const v = describeNotification(n('1', 'something_new', { destination_id: 'd9', destination_name: 'NAS' }))
    expect(v.status).toBe('idle')
    expect(v.icon).toBe(Bell)
    expect(v.resource).toBe('destination')
    expect(v.links[0]!.to).toBe('/destinations/d9')
  })
})

describe('notificationLinks', () => {
  it('leads with the object of the event, then related ones', () => {
    const links = notificationLinks(n('1', 'job_failure', { job_id: 'j1', policy_id: 'p1', policy_name: 'Web' }))
    expect(links.map((l) => l.to)).toEqual(['/jobs/j1', '/policies/p1'])
    const stale = notificationLinks(n('1', 'policy_stale', { policy_id: 'p1', policy_name: 'Web' }))
    expect(stale).toEqual([{ resource: 'policy', name: 'Web', to: '/policies/p1' }])
  })

  it('skips the zero UUID of a job without a policy', () => {
    const links = notificationLinks(n('1', 'job_success', { job_id: 'j1', policy_id: '00000000-0000-0000-0000-000000000000' }))
    expect(links.map((l) => l.resource)).toEqual(['job'])
  })

  it('is empty when the payload names nothing', () => {
    expect(notificationLinks(n('1', 'job_success', {}))).toEqual([])
  })
})

describe('type filters', () => {
  it('lists the types of a severity and of a resource', () => {
    expect(typesOfSeverity('failing')).toEqual(expect.arrayContaining(['job_failure', 'destination_snapshots_vanished']))
    expect(typesOfResource('agent')).toEqual(['agent_offline', 'agent_online'])
  })

  it('intersects severities and resources, and is undefined without a choice', () => {
    expect(typeFilter([], [])).toBeUndefined()
    expect(typeFilter(['failing'], ['job'])).toEqual(['job_failure'])
    expect(typeFilter(['stale'], ['agent'])).toEqual([])
  })
})

describe('humanizeBody', () => {
  it('rewrites RFC 3339 timestamps and keeps the rest', () => {
    const out = humanizeBody('Agent "web-01" stopped responding at 2026-12-03T07:42:26Z.')
    expect(out).not.toContain('2026-12-03T07:42:26Z')
    expect(out).toMatch(/^Agent "web-01" stopped responding at .+2026.+\.$/)
  })
})

describe('collapseRepeats', () => {
  it('collapses neighbouring repeats about one object, and nothing else', () => {
    const items = [
      n('1', 'agent_offline', { agent_id: 'a1' }),
      n('2', 'agent_offline', { agent_id: 'a1' }, true),
      n('3', 'agent_offline', { agent_id: 'a2' }),
      n('4', 'agent_offline', { agent_id: 'a1' }),
    ]
    const out = collapseRepeats(items)
    expect(out.map((e) => e.items.map((i) => i.id))).toEqual([['1', '2'], ['3'], ['4']])
    expect(out[0]!.unread).toBe(true)
  })

  it('collapses job events by policy', () => {
    const items = [
      n('1', 'job_failure', { job_id: 'j1', policy_id: 'p1' }),
      n('2', 'job_failure', { job_id: 'j2', policy_id: 'p1' }),
      n('3', 'job_success', { job_id: 'j3', policy_id: 'p1' }),
    ]
    expect(collapseRepeats(items).map((e) => e.items.length)).toEqual([2, 1])
  })
})
