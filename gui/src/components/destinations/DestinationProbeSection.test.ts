import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage, settle } from '@/test/mount'
import { api } from '@/services/api'
import type { Destination, ProbeDestinationResponse } from '@/types'
import DestinationProbeSection from './DestinationProbeSection.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const allowed = { status: 'allowed' as const }

const destination = {
  id: 'd1',
  name: 'b2',
  type: 's3',
  updated_at: '2026-12-01T09:00:00Z',
  append_only: true,
  retention_agent_id: 'a1',
  retention_agent_name: 'icarus',
  probe_results: {},
} as unknown as Destination

const response: ProbeDestinationResponse = {
  role: 'backup',
  agent_id: 'a1',
  agent_name: 'icarus',
  probed_at: '2026-12-01T10:00:00Z',
  result: {
    backend: 's3',
    reachable: allowed,
    list: allowed,
    read: allowed,
    write: allowed,
    delete: allowed,
    version_delete: { status: 'denied', detail: 'AccessDenied' },
    versioning: 'enabled',
    retention_mode: 'GOVERNANCE',
    retain_until: '2026-12-31T10:00:00Z',
    left_behind: ['.arkeep-probe/20261201T100000Z-abc'],
  },
}

async function mount(dest: Destination = destination) {
  const { wrapper } = await mountPage(DestinationProbeSection, { props: { destination: dest }, stubs: { AsyncCombobox: true } })
  return wrapper
}

describe('DestinationProbeSection', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
  })

  it('tests the destination from the maintenance agent and shows what the key can do', async () => {
    vi.mocked(api).mockResolvedValue({ data: response })
    const wrapper = await mount()
    expect(wrapper.find('[data-testid="probe-never"]').exists()).toBe(true)

    await wrapper.find('[data-testid="probe-run"]').trigger('click')
    await settle()

    expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1/probe', { method: 'POST', body: { agent_id: 'a1', role: 'backup' } })
    expect(wrapper.emitted('changed')).toBeTruthy()
    expect(wrapper.find('[data-testid="probe-backup-write"]').text()).toBe('Allowed')
    expect(wrapper.find('[data-testid="probe-backup-versionDelete"]').text()).toBe('Denied')
    expect(wrapper.text()).toContain('AccessDenied')
    expect(wrapper.find('[data-testid="probe-versioning"]').text()).toBe('Enabled')
    expect(wrapper.find('[data-testid="probe-object-lock"]').text()).toContain('GOVERNANCE')
    // Marked append-only, yet the key deletes: said plainly.
    expect(wrapper.find('[data-testid="probe-warning-appendOnlyCanDelete"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="probe-warning-leftBehind"]').text()).toContain('.arkeep-probe/20261201T100000Z-abc')
    expect(wrapper.find('[data-testid="probe-warning-versionsDeletable"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="probe-stale"]').exists()).toBe(false)
  })

  it('uses the agent picked in the combobox', async () => {
    vi.mocked(api).mockResolvedValue({ data: response })
    const wrapper = await mount()
    wrapper.findComponent({ name: 'AsyncCombobox' }).vm.$emit('update:model-value', 'a2')
    await settle()
    await wrapper.find('[data-testid="probe-run"]').trigger('click')
    await settle()
    expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1/probe', { method: 'POST', body: { agent_id: 'a2', role: 'backup' } })
  })

  it('cannot run without an agent', async () => {
    const wrapper = await mount({ ...destination, retention_agent_id: '', retention_agent_name: '' })
    expect(wrapper.find('[data-testid="probe-run"]').attributes('disabled')).toBeDefined()
  })

  it('shows a stored probe, marked stale when what it tested changed', async () => {
    const { role: _role, ...record } = response
    const wrapper = await mount({ ...destination, probe_results: { backup: { ...record, stale: true } } })
    expect(wrapper.find('[data-testid="probe-result-backup"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="probe-stale"]').exists()).toBe(true)
  })

  it('does not mark a probe stale for an unrelated edit of the destination', async () => {
    const { role: _role, ...record } = response
    // updated_at moved after the probe (another role's probe, a rename,
    // bookkeeping), but the server says the probed target is unchanged.
    const wrapper = await mount({ ...destination, updated_at: '2026-12-02T09:00:00Z', probe_results: { backup: { ...record, stale: false } } })
    expect(wrapper.find('[data-testid="probe-stale"]').exists()).toBe(false)
  })

  it('offers no credential role where the API knows no maintenance credentials', async () => {
    const wrapper = await mount()
    expect(wrapper.find('[data-testid="probe-role"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="probe-role-hint"]').exists()).toBe(false)
  })

  it('disables the maintenance role, with a hint, when the destination has no maintenance credentials', async () => {
    vi.mocked(api).mockResolvedValue({ data: response })
    const wrapper = await mount({ ...destination, has_maintenance_credentials: false } as Destination)
    const maintenance = wrapper.find('[data-testid="probe-role"] option[value="maintenance"]')
    expect(maintenance.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="probe-role-hint"]').exists()).toBe(true)

    await wrapper.find('[data-testid="probe-run"]').trigger('click')
    await settle()
    expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1/probe', { method: 'POST', body: { agent_id: 'a1', role: 'backup' } })
  })

  it('tests the maintenance credentials when the admin picks them', async () => {
    vi.mocked(api).mockResolvedValue({ data: { ...response, role: 'maintenance' } })
    const wrapper = await mount({ ...destination, has_maintenance_credentials: true } as Destination)
    expect(wrapper.find('[data-testid="probe-role-hint"]').exists()).toBe(false)
    const maintenance = wrapper.find('[data-testid="probe-role"] option[value="maintenance"]')
    expect(maintenance.attributes('disabled')).toBeUndefined()

    await wrapper.find('[data-testid="probe-role"]').setValue('maintenance')
    await wrapper.find('[data-testid="probe-run"]').trigger('click')
    await settle()
    expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1/probe', { method: 'POST', body: { agent_id: 'a1', role: 'maintenance' } })
    expect(wrapper.find('[data-testid="probe-result-maintenance"]').exists()).toBe(true)
  })

  it('shows why the test could not run', async () => {
    vi.mocked(api).mockRejectedValue(new Error('boom'))
    const wrapper = await mount()
    await wrapper.find('[data-testid="probe-run"]').trigger('click')
    await settle()
    expect(wrapper.find('[data-testid="probe-error"]').text()).toBe('The test could not run')
    expect(wrapper.emitted('changed')).toBeFalsy()
  })
})
