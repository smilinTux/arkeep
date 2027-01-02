import { afterEach, describe, expect, it } from 'vitest'
import { i18n } from '@/i18n'
import {
  attentionItems,
  dayStatus,
  daysSummary,
  fleetHeadline,
  machineReason,
  policyReason,
  summarizeFleet,
  type DestinationHealth,
  type MachineHealth,
  type PolicyHealth,
} from './fleetHealth'

const NOW = new Date('2026-12-03T12:00:00Z').getTime()
const hoursAgo = (h: number) => new Date(NOW - h * 3600_000).toISOString()

function policy(over: Partial<PolicyHealth> = {}): PolicyHealth {
  return {
    policy_id: 'p', name: 'Web files', enabled: true, health: 'healthy', running: false,
    created_at: hoursAgo(1000), last_success_at: hoursAgo(3), stale_after_hours: 48,
    last_job: { id: 'j', status: 'succeeded', partial: false, ended_at: hoursAgo(3) },
    failing_destinations: [], ...over,
  }
}

function machine(name: string, health: MachineHealth['health'], policies: PolicyHealth[], over: Partial<MachineHealth> = {}): MachineHealth {
  return {
    agent_id: name, name, online: true, last_seen_at: hoursAgo(0), health,
    last_success_at: policies.map((p) => p.last_success_at).filter(Boolean).sort().pop() ?? null,
    days: [], policies, ...over,
  }
}

afterEach(() => {
  i18n.global.locale.value = 'en'
})

describe('fleet headline', () => {
  it('says how many machines need attention', () => {
    const s = summarizeFleet([
      machine('db-01', 'failing', [policy({ health: 'failing' })]),
      machine('web-01', 'healthy', [policy()]),
      machine('nas-01', 'warning', [policy({ health: 'warning' })]),
    ], NOW)
    expect(s).toMatchObject({ total: 3, attention: 2, status: 'failing' })
    expect(fleetHeadline(s)).toBe('2 of 3 machines need attention')
    expect(fleetHeadline({ ...s, attention: 1 })).toBe('1 of 3 machines needs attention')
  })

  it('says all machines backed up in the last 24 h only when they all did', () => {
    const fresh = summarizeFleet([machine('a', 'healthy', [policy()]), machine('b', 'running', [policy({ running: true })])], NOW)
    expect(fresh).toMatchObject({ attention: 0, running: 1, recent: 2, status: 'healthy' })
    expect(fleetHeadline(fresh)).toBe('All 2 machines backed up in the last 24 h')

    const weekly = summarizeFleet([machine('a', 'healthy', [policy()]), machine('b', 'healthy', [policy({ last_success_at: hoursAgo(80) })])], NOW)
    expect(fleetHeadline(weekly)).toBe('All 2 machines are backed up on schedule')
    expect(fleetHeadline(summarizeFleet([machine('a', 'healthy', [policy()])], NOW))).toBe('Your machine was backed up in the last 24 h')
  })

  it('leaves idle machines out of the count', () => {
    const s = summarizeFleet([machine('a', 'healthy', [policy()]), machine('new', 'idle', [])], NOW)
    expect(fleetHeadline(s)).toBe('Your machine was backed up in the last 24 h')
    expect(fleetHeadline(summarizeFleet([machine('new', 'idle', [])], NOW))).toBe('No backups have run yet')
    expect(fleetHeadline(summarizeFleet([], NOW))).toBe('No machines yet')
  })

  it('finds the newest good backup of the fleet', () => {
    const s = summarizeFleet([machine('a', 'healthy', [policy({ last_success_at: hoursAgo(5) })]), machine('b', 'healthy', [policy({ last_success_at: hoursAgo(1) })])], NOW)
    expect(s.lastSuccessAt).toBe(hoursAgo(1))
  })
})

describe('reasons', () => {
  it('names a failing destination and for how long', () => {
    const p = policy({
      health: 'warning',
      failing_destinations: [{ destination_id: 'd', name: 'Offsite S3', since: hoursAgo(12 * 24 + 2), runs: 12 }],
    })
    expect(policyReason(p, NOW)).toBe('Destination Offsite S3 failing for 12 days')
    expect(policyReason({ ...p, failing_destinations: [p.failing_destinations[0]!, { ...p.failing_destinations[0]!, name: 'NAS' }] }, NOW))
      .toBe('2 destinations failing for 12 days')
    expect(policyReason({ ...p, health: 'failing', failing_destinations: [] }, NOW)).toBe('Last backup failed')
    // A partial success is not called a failure.
    expect(policyReason({ ...p, health: 'warning', failing_destinations: [] }, NOW))
      .toBe('Last backup saved on some destinations only')
  })

  it('says first that a failing policy is being backed up again', () => {
    const p = policy({
      health: 'failing', running: true, running_job_id: 'j2',
      failing_destinations: [{ destination_id: 'd', name: 'Offsite S3', since: hoursAgo(3), runs: 2 }],
    })
    expect(policyReason(p, NOW)).toMatch(/^Backing up now\. Destination Offsite S3 failing for 3/)
    expect(policyReason(p, NOW, 24)).toMatch(/^Backing up now, 24%\. Destination Offsite S3 failing for 3/)
    // A healthy policy that runs has no trouble to name.
    expect(policyReason(policy({ health: 'running', running: true }), NOW)).toBe('Backing up now')
  })

  it('says what is unusual about a backup nobody reviewed yet', () => {
    const p = policy({
      health: 'warning', running: true,
      unusual: { snapshot_id: 's1', created_at: hoursAgo(5), reasons: ['files_missing', 'from_a_newer_server'], files: 0, usual_files: 4800, bytes: 0, usual_bytes: 0, new_data_percent: 0, usual_new_data_percent: 0 },
    })
    // The next run does not mend it, so it does not read as being retried.
    expect(policyReason(p, NOW)).toBe(`Unusual backup. Files: 0, usually about ${(4800).toLocaleString()}`)
    expect(policyReason({ ...p, health: 'failing', running: false }, NOW)).toBe('Last backup failed')
  })

  it('says which restore test failed, which a new backup does not mend', () => {
    const p = policy({
      health: 'warning', running: true,
      failed_restore_test: { destination_id: 'd1', name: 'Offsite S3', job_id: 'rt', at: hoursAgo(30) },
    })
    expect(policyReason(p, NOW)).toBe('Last restore test on Offsite S3 failed')
    expect(policyReason({ ...p, health: 'failing', running: false }, NOW)).toBe('Last backup failed')
    // The test is the job to open, not the good backup after it.
    expect(attentionItems([machine('a', 'warning', [p])], NOW)).toMatchObject([
      { status: 'warning', jobId: 'rt', destinationId: 'd1', since: hoursAgo(30) },
    ])
  })

  it('says how long a stale policy has gone without a good backup', () => {
    expect(policyReason(policy({ health: 'stale', last_success_at: hoursAgo(5 * 24) }), NOW)).toBe('No good backup for 5 days')
    expect(policyReason(policy({ health: 'stale', last_success_at: null }), NOW)).toBe('No good backup yet')
  })

  it('has nothing to say about a healthy policy', () => {
    expect(policyReason(policy(), NOW)).toBeNull()
    expect(machineReason(machine('a', 'healthy', [policy()]), NOW)).toBeNull()
  })

  it('names the worst policy of a machine and counts the others', () => {
    const m = machine('db-01', 'failing', [
      policy({ name: 'Database', health: 'failing', failing_destinations: [] }),
      policy({ name: 'Logs', health: 'stale', last_success_at: hoursAgo(72) }),
      policy({ name: 'Config' }),
    ])
    expect(machineReason(m, NOW)).toBe('Database: Last backup failed, and 1 more')
    expect(machineReason(machine('new', 'idle', []), NOW)).toBe('No backup policy')
    expect(machineReason(machine('off', 'idle', [policy({ enabled: false, health: 'idle' })]), NOW)).toBe('Backups turned off')
  })

  it('reads in Chinese', () => {
    i18n.global.locale.value = 'zh-CN'
    expect(policyReason(policy({ health: 'stale', last_success_at: hoursAgo(72) }), NOW)).toBe('3天没有成功的备份')
  })
})

describe('attentionItems', () => {
  it('lists enabled policies that need attention, worst first, oldest trouble first', () => {
    const failing = policy({ policy_id: 'f', health: 'failing', last_job: { id: 'jf', status: 'failed', partial: false, ended_at: hoursAgo(2) } })
    const stale = policy({ policy_id: 's', health: 'stale', last_success_at: hoursAgo(100) })
    const older = policy({
      policy_id: 'w1', health: 'warning',
      last_job: { id: 'jw1', status: 'failed', partial: true, ended_at: hoursAgo(1) },
      failing_destinations: [{ destination_id: 'd1', name: 'S3', since: hoursAgo(300), runs: 12 }],
    })
    const newer = policy({
      policy_id: 'w2', health: 'warning',
      last_job: { id: 'jw2', status: 'failed', partial: true, ended_at: hoursAgo(1) },
      failing_destinations: [{ destination_id: 'd2', name: 'B2', since: hoursAgo(30) }, { destination_id: 'd3', name: 'C', since: hoursAgo(20) }].map((d) => ({ ...d, runs: 1 })),
    })
    const off = policy({ policy_id: 'off', enabled: false, health: 'idle' })
    const items = attentionItems([
      machine('a', 'warning', [newer, older]),
      machine('b', 'failing', [failing, stale, off]),
      machine('c', 'healthy', [policy()]),
    ], NOW)

    expect(items.map((i) => i.policy?.policy_id)).toEqual(['f', 's', 'w1', 'w2'])
    const [f, s, w1, w2] = items
    expect(f).toMatchObject({ status: 'failing', jobId: 'jf', destinationId: null, since: hoursAgo(2) })
    expect(s).toMatchObject({ status: 'stale', jobId: null, since: hoursAgo(100), reason: 'No good backup for 4 days' })
    // One failing destination of a partial success can be opened directly.
    expect(w1).toMatchObject({ jobId: 'jw1', destinationId: 'd1', since: hoursAgo(300) })
    expect(w2).toMatchObject({ destinationId: null })
  })
})

describe('sparkline days', () => {
  it('colours a day by its worst outcome', () => {
    expect(dayStatus({ date: 'd', succeeded: 3, failed: 1, partial: 0 })).toBe('failing')
    expect(dayStatus({ date: 'd', succeeded: 3, failed: 1, partial: 1 })).toBe('warning')
    expect(dayStatus({ date: 'd', succeeded: 1, failed: 0, partial: 0 })).toBe('healthy')
    expect(dayStatus({ date: 'd', succeeded: 0, failed: 0, partial: 0 })).toBeNull()
  })

  it('sums the days for screen readers', () => {
    expect(daysSummary([
      { date: 'a', succeeded: 5, failed: 2, partial: 1 },
      { date: 'b', succeeded: 4, failed: 0, partial: 0 },
    ])).toBe('Backups over the last 2 days: 9 succeeded, 1 partly succeeded, 1 failed.')
  })
})

describe('overdue maintenance of destinations', () => {
  function destination(over: Partial<DestinationHealth> = {}): DestinationHealth {
    return {
      destination_id: 'd1', name: 'Offsite S3', health: 'stale', agent_id: 'maint',
      retention: { overdue: true, last_success_at: hoursAgo(9 * 24 + 1), stale_after_hours: 48, stale_since: hoursAgo(7 * 24) },
      check: { overdue: false, last_success_at: hoursAgo(5), stale_after_hours: 48, stale_since: null },
      ...over,
    }
  }

  it('names the overdue retention on the machine that runs it', () => {
    const m = machine('maint', 'stale', [policy()], {
      overdue_maintenance: [{ destination_id: 'd1', name: 'Offsite S3', kind: 'retention', last_success_at: hoursAgo(9 * 24 + 1) }],
    })
    expect(machineReason(m, NOW)).toBe('No retention on Offsite S3 for 9 days')
  })

  it('says when the maintenance never succeeded, and counts the rest', () => {
    const m = machine('maint', 'stale', [], {
      overdue_maintenance: [
        { destination_id: 'd1', name: 'Offsite S3', kind: 'check', last_success_at: null },
        { destination_id: 'd2', name: 'NAS', kind: 'retention', last_success_at: hoursAgo(100) },
      ],
    })
    expect(machineReason(m, NOW)).toBe('Integrity check on Offsite S3 has never succeeded, and 1 more')
  })

  it('keeps a stale policy first and counts the maintenance with the others', () => {
    const m = machine('maint', 'stale', [policy({ health: 'stale', last_success_at: hoursAgo(72) })], {
      overdue_maintenance: [{ destination_id: 'd1', name: 'Offsite S3', kind: 'retention', last_success_at: null }],
    })
    expect(machineReason(m, NOW)).toBe('No good backup for 3 days, and 1 more')
  })

  it('puts each overdue retention or check on the attention list', () => {
    const maint = machine('maint', 'stale', [policy()])
    const items = attentionItems([maint], NOW, [
      destination(),
      destination({ destination_id: 'd2', name: 'NAS', health: 'healthy', retention: null }),
    ])
    expect(items).toHaveLength(1)
    expect(items[0]).toMatchObject({
      key: 'd1:retention', status: 'stale', policy: null, machine: maint, jobId: null, destinationId: 'd1',
      reason: 'No retention on Offsite S3 for 9 days',
    })
    expect(items[0]!.maintenance?.kind).toBe('retention')
  })

  it('puts a failed or overdue server backup on the attention list, worst first', () => {
    const server = (health: 'failing' | 'stale' | 'healthy' | 'idle', last: string | null = hoursAgo(72)) => ({
      health, enabled: health !== 'idle', overdue: health === 'stale', last_status: health === 'failing' ? 'failed' : 'succeeded',
      last_job_id: 'sj', last_success_at: last, stale_after_hours: 48,
    })
    const stale = policy({ policy_id: 's', health: 'stale', last_success_at: hoursAgo(100) })
    const failing = attentionItems([machine('m', 'stale', [stale])], NOW, [], server('failing'))
    expect(failing.map((i) => i.key)).toEqual(['server-backup', 'm:s'])
    expect(failing[0]).toMatchObject({
      status: 'failing', machine: null, policy: null, maintenance: null, jobId: 'sj', destinationId: null,
      reason: 'Last server backup failed',
    })
    expect(attentionItems([], NOW, [], server('stale'))[0]).toMatchObject({ status: 'stale', jobId: null, reason: 'No server backup for 3 days' })
    expect(attentionItems([], NOW, [], server('stale', null))[0]!.reason).toBe('No server backup yet')
    expect(attentionItems([], NOW, [], server('healthy'))).toEqual([])
    expect(attentionItems([], NOW, [], server('idle'))).toEqual([])
  })
})
