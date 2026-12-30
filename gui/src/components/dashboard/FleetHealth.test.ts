import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'
import type { FleetHealthResponse, MachineHealth, PolicyHealth } from '@/lib/fleetHealth'
import FleetHealth from './FleetHealth.vue'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({
  api,
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const ago = (h: number) => new Date(Date.now() - h * 3600_000).toISOString()
const days = Array.from({ length: 14 }, (_, i) => ({ date: `2026-01-${String(i + 1).padStart(2, '0')}`, succeeded: 1, failed: i === 13 ? 1 : 0, partial: 0 }))

function policy(over: Partial<PolicyHealth>): PolicyHealth {
  return {
    policy_id: 'p', name: 'Policy', enabled: true, health: 'healthy', running: false, created_at: ago(1000),
    last_success_at: ago(3), stale_after_hours: 48,
    last_job: { id: 'job-ok', status: 'succeeded', partial: false, ended_at: ago(3) },
    failing_destinations: [], ...over,
  }
}

function machine(name: string, health: MachineHealth['health'], policies: PolicyHealth[]): MachineHealth {
  return { agent_id: `agent-${name}`, name, online: name !== 'laptop-ana', last_seen_at: ago(0), health, last_success_at: policies[0]?.last_success_at ?? null, days, policies }
}

const fleet: FleetHealthResponse = {
  generated_at: ago(0),
  days: 14,
  machines: [
    machine('db-01', 'failing', [policy({
      policy_id: 'db', name: 'Database', health: 'failing', last_success_at: ago(50),
      last_job: { id: 'job-failed', status: 'failed', partial: false, ended_at: ago(2) },
      failing_destinations: [{ destination_id: 'nas', name: 'Primary NAS', since: ago(26), runs: 2 }],
    })]),
    machine('laptop-ana', 'stale', [policy({ policy_id: 'home', name: 'Home folder', health: 'stale', last_success_at: ago(24 * 6) })]),
    machine('web-01', 'healthy', [policy({ policy_id: 'web', name: 'Web files' })]),
  ],
}

async function mountAs(role: 'admin' | 'user', answer: unknown = { data: fleet }) {
  api.mockImplementation(async (url: string, opts?: { method?: string }) => {
    if (opts?.method === 'POST') return { data: { job_id: 'new-job' } }
    if (url === '/api/v1/dashboard/health') {
      if (answer instanceof Error) throw answer
      return answer
    }
    throw new Error(`unexpected ${url}`)
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  return mountPage(FleetHealth, { pinia })
}

describe('FleetHealth', () => {
  beforeEach(() => {
    api.mockReset()
  })

  it('says in one sentence how many machines need attention', async () => {
    const { wrapper } = await mountAs('user')
    const headline = wrapper.get('[data-testid="fleet-headline"]')
    expect(headline.text()).toBe('2 of 3 machines need attention')
    expect(headline.attributes('data-status')).toBe('failing')
  })

  it('shows the machines worst first, with a sparkline and the reason', async () => {
    const { wrapper } = await mountAs('user')
    const tiles = wrapper.findAll('[data-testid="machine-tile"]')
    expect(tiles.map((t) => t.attributes('data-health'))).toEqual(['failing', 'stale', 'healthy'])
    expect(tiles[0]!.attributes('href')).toBe('/agents/agent-db-01')
    expect(tiles[0]!.get('[data-testid="machine-reason"]').text()).toBe('Destination Primary NAS failing for 1 day')
    expect(tiles[1]!.text()).toContain('Offline')
    expect(tiles[2]!.find('[data-testid="machine-reason"]').exists()).toBe(false)
    expect(tiles[0]!.get('[data-testid="sparkline"]').attributes('aria-label'))
      .toBe('Backups over the last 14 days: 14 succeeded, 0 partly succeeded, 1 failed.')
    expect(tiles[0]!.findAll('rect')).toHaveLength(14)
  })

  it('lists what needs attention with the action that helps', async () => {
    const { wrapper } = await mountAs('user')
    const rows = wrapper.findAll('[data-testid="attention-list"] > li')
    expect(rows.map((r) => r.attributes('data-status'))).toEqual(['failing', 'stale'])
    expect(rows[0]!.text()).toContain('Database')
    expect(rows[0]!.get('a[href="/jobs/job-failed"]').text()).toBe('Open job')
    // The policy name links to it too; the action is the last link.
    expect(rows[1]!.findAll('a[href="/policies/home"]').map((a) => a.text())).toEqual(['Home folder', 'Open policy'])
    // Only admins can start a backup.
    expect(wrapper.text()).not.toContain('Run now')
  })

  it('lets an admin run a stale policy now and opens its job', async () => {
    const { wrapper, router } = await mountAs('admin')
    const row = wrapper.findAll('[data-testid="attention-list"] > li')[1]!
    await row.get('button').trigger('click')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/policies/home/trigger', { method: 'POST' })
    expect(router.push).toHaveBeenCalledWith('/jobs/new-job')
  })

  it('shows a failing policy that is being backed up again as running, with its job', async () => {
    const db = fleet.machines[0]!
    const again = { ...db, policies: [{ ...db.policies[0]!, running: true, running_job_id: 'job-now' }] }
    const { wrapper } = await mountAs('admin', { data: { ...fleet, machines: [again] } })
    const row = wrapper.get('[data-testid="attention-list"] > li')
    expect(row.get('[data-testid="attention-reason"]').text()).toMatch(/^Backing up now\. Destination Primary NAS failing/)
    expect(row.get('[data-testid="attention-reason"]').classes()).toContain('text-status-running')
    expect(row.find('a[href="/jobs/job-now"]').exists()).toBe(true)
    expect(row.find('a[href="/jobs/job-failed"]').exists()).toBe(false)
    expect(row.text()).not.toContain('Run now')
    expect(wrapper.get('[data-testid="machine-reason"]').classes()).toContain('text-status-running')
  })

  it('lets an admin compare an unusual backup and mark it as reviewed', async () => {
    const db = fleet.machines[0]!
    const unusual = { snapshot_id: 'snap-1', created_at: ago(2), reasons: ['size_dropped'], files: 1, usual_files: 1, bytes: 1024, usual_bytes: 40 * 1024 * 1024, new_data_percent: 0, usual_new_data_percent: 0 }
    const odd = { ...db, health: 'warning' as const, policies: [policy({ health: 'warning', unusual })] }
    const data = { data: { ...fleet, machines: [odd] } }
    const { wrapper } = await mountAs('admin', data)
    const row = wrapper.get('[data-testid="attention-list"] > li')
    expect(row.get('[data-testid="attention-reason"]').text()).toBe('Unusual backup: 1 KB of data, usually about 40 MB')
    expect(row.find('a[href="/snapshots/snap-1/compare"]').exists()).toBe(true)
    const loads = () => api.mock.calls.filter(([url]) => url === '/api/v1/dashboard/health').length
    const before = loads()
    await row.findAll('button').find((b) => b.text() === 'Mark as reviewed')!.trigger('click')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/snapshots/snap-1/unusual/accept', { method: 'POST' })
    expect(loads()).toBe(before + 1)

    const asUser = await mountAs('user', data)
    expect(asUser.wrapper.text()).not.toContain('Mark as reviewed')
  })

  it('says when everything is backed up and hides the attention list', async () => {
    const { wrapper } = await mountAs('user', { data: { ...fleet, machines: [fleet.machines[2]] } })
    expect(wrapper.get('[data-testid="fleet-headline"]').text()).toBe('Your machine was backed up in the last 24 h')
    expect(wrapper.find('[data-testid="attention-list"]').exists()).toBe(false)
  })

  it('points to the agents page when there is no machine yet', async () => {
    const { wrapper } = await mountAs('user', { data: { ...fleet, machines: [] } })
    expect(wrapper.get('[data-testid="fleet-headline"]').text()).toBe('No machines yet')
    expect(wrapper.find('a[href="/agents"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="fleet-grid"]').exists()).toBe(false)
  })

  it('offers a retry when it cannot load', async () => {
    const { wrapper } = await mountAs('user', new Error('down'))
    expect(wrapper.text()).toContain('Could not load the health of your machines.')
    api.mockImplementation(async () => ({ data: fleet }))
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="fleet-headline"]').text()).toBe('2 of 3 machines need attention')
  })

  it('shows overdue retention on the destination tile, the machine that runs it and the attention list', async () => {
    const maint: MachineHealth = {
      ...machine('web-01', 'stale', [policy({ policy_id: 'web', name: 'Web files' })]),
      overdue_maintenance: [{ destination_id: 'offsite', name: 'Offsite S3', kind: 'retention', last_success_at: ago(24 * 9 + 1) }],
    }
    const withDestinations: FleetHealthResponse = {
      ...fleet,
      machines: [maint],
      destinations: [
        {
          destination_id: 'offsite', name: 'Offsite S3', health: 'stale', agent_id: 'agent-web-01',
          retention: { overdue: true, last_success_at: ago(24 * 9 + 1), stale_after_hours: 48, stale_since: ago(24 * 7) },
          check: null,
        },
        {
          destination_id: 'nas', name: 'Primary NAS', health: 'healthy', agent_id: 'agent-web-01', retention: null,
          check: { overdue: false, last_success_at: ago(5), stale_after_hours: 48, stale_since: null },
        },
      ],
    }
    const { wrapper, router } = await mountAs('admin', { data: withDestinations })

    expect(wrapper.get('[data-testid="machine-tile"] [data-testid="machine-reason"]').text()).toBe('No retention on Offsite S3 for 9 days')

    const tiles = wrapper.findAll('[data-testid="destination-tile"]')
    expect(tiles.map((t) => t.attributes('data-health'))).toEqual(['stale', 'healthy'])
    expect(tiles[0]!.attributes('href')).toBe('/destinations/offsite')
    expect(tiles[0]!.text()).toContain('Last retention')
    expect(tiles[0]!.text()).toContain('overdue')
    expect(tiles[1]!.text()).toContain('Last integrity check')
    expect(tiles[1]!.text()).not.toContain('overdue')

    const rows = wrapper.findAll('[data-testid="attention-list"] > li')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.text()).toContain('Retention on Offsite S3')
    expect(rows[0]!.text()).toContain('No retention on Offsite S3 for 9 days')
    expect(rows[0]!.findAll('a[href="/destinations/offsite"]').map((a) => a.text())).toEqual(['Offsite S3', 'Open destination'])
    await rows[0]!.get('button').trigger('click')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/destinations/offsite/trigger-retention', { method: 'POST' })
    expect(router.push).toHaveBeenCalledWith('/jobs/new-job')
  })

  it('shows twelve machines of a large fleet until asked for all', async () => {
    const many = Array.from({ length: 15 }, (_, i) => machine(`host-${String(i).padStart(2, '0')}`, 'healthy', [policy({})]))
    const { wrapper } = await mountAs('user', { data: { ...fleet, machines: many } })
    expect(wrapper.findAll('[data-testid="machine-tile"]')).toHaveLength(12)
    const more = wrapper.findAll('button').find((b) => b.text().includes('Show all 15 machines'))!
    await more.trigger('click')
    expect(wrapper.findAll('[data-testid="machine-tile"]')).toHaveLength(15)
  })
})
