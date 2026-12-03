import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { useCommandPalette } from '@/composables/useCommandPalette'
import { useOnboardingDismissal } from '@/lib/onboarding'
import { useAddAgent } from '@/composables/useAddAgent'
import { api } from '@/services/api'
import type { User } from '@/types'
import CommandPalette from './CommandPalette.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (e: unknown, fallback: string) => (e as Error)?.message || fallback,
}))

const AGENTS = [
  { id: 'a1', name: 'db-01', hostname: 'db-01', os: 'linux', status: 'online' },
  { id: 'a2', name: 'web-01', hostname: 'web-01', os: 'linux', status: 'offline' },
]
const POLICIES = [
  { id: 'p1', name: 'Postgres dumps', agent_name: 'db-01', enabled: true, destinations: [{ destination_name: 'Primary NAS' }], recent_jobs: [{ status: 'succeeded' }] },
  { id: 'p2', name: 'Web server files', agent_name: 'web-01', enabled: true, destinations: [], recent_jobs: [] },
]
const DESTINATIONS = [
  { id: 'd1', name: 'Primary NAS', type: 'local', last_check_status: 'succeeded', retention_agent_id: 'a1' },
]

function respond(url: string, options?: { method?: string }) {
  if (options?.method === 'POST') return Promise.resolve({ data: { job_id: 'j9' } })
  const items = url.startsWith('/api/v1/agents') ? AGENTS
    : url.startsWith('/api/v1/policies') ? POLICIES
      : url.startsWith('/api/v1/destinations') ? DESTINATIONS
        : []
  return Promise.resolve({ data: { items, total: items.length } })
}

async function open(role: 'admin' | 'user' = 'admin') {
  vi.mocked(api).mockReset()
  vi.mocked(api).mockImplementation(respond as never)
  window.localStorage.clear()
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  const mounted = await mountPage(CommandPalette, { pinia, attachTo: document.body, stubs: { PolicySheet: true, DestinationSheet: true } })
  useCommandPalette().paletteOpen.value = true
  await flushPromises()
  return mounted
}

function groupIds(wrapper: Awaited<ReturnType<typeof open>>['wrapper']) {
  return wrapper.findAll('[data-testid^="palette-group-"]').map((g) => g.attributes('data-testid')!.replace('palette-group-', ''))
}

async function type(wrapper: Awaited<ReturnType<typeof open>>['wrapper'], text: string) {
  await wrapper.find('[data-testid="palette-input"]').setValue(text)
  await flushPromises()
}

describe('CommandPalette', () => {
  // The listbox scrolls its highlighted item into view; jsdom has no layout.
  beforeAll(() => { Element.prototype.scrollIntoView = vi.fn() })
  afterEach(() => { useCommandPalette().paletteOpen.value = false })

  it('opens on pages and actions, and loads the lists once', async () => {
    const { wrapper } = await open()
    expect(groupIds(wrapper)).toEqual(['pages', 'actions'])
    expect(wrapper.text()).toContain('Dashboard')
    expect(wrapper.text()).toContain('New policy')
    expect(vi.mocked(api).mock.calls.map((c) => c[0])).toEqual(expect.arrayContaining([
      '/api/v1/agents?limit=100', '/api/v1/policies?limit=100', '/api/v1/destinations?limit=100',
    ]))
  })

  it('finds a policy by the name of its agent and offers to run it', async () => {
    const { wrapper } = await open()
    await type(wrapper, 'db-01')
    expect(groupIds(wrapper)[0]).toBe('agents')
    expect(wrapper.find('[data-testid="palette-item-policy:p1"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="palette-item-action:run:p1"]').text()).toContain('Run backup now: Postgres dumps')
    expect(wrapper.find('[data-testid="palette-item-policy:p2"]').exists()).toBe(false)
  })

  it('opens the object picked and remembers it under Recent', async () => {
    const { wrapper, router } = await open()
    await type(wrapper, 'web')
    await wrapper.find('[data-testid="palette-item-agent:a2"]').trigger('click')
    await flushPromises()
    expect(router.push).toHaveBeenCalledWith('/agents/a2')
    expect(useCommandPalette().paletteOpen.value).toBe(false)

    useCommandPalette().paletteOpen.value = true
    await flushPromises()
    expect(groupIds(wrapper)[0]).toBe('recent')
    expect(wrapper.find('[data-testid="palette-item-recent:agent:a2"]').text()).toContain('web-01')
  })

  it('runs a backup and opens its job', async () => {
    const { wrapper, router } = await open()
    await type(wrapper, 'run postgres')
    await wrapper.find('[data-testid="palette-item-action:run:p1"]').trigger('click')
    await flushPromises()
    expect(api).toHaveBeenCalledWith('/api/v1/policies/p1/trigger', { method: 'POST' })
    expect(router.push).toHaveBeenCalledWith('/jobs/j9')
  })

  it('stays open and says why when an action fails', async () => {
    const { wrapper, router } = await open()
    vi.mocked(api).mockImplementation(((url: string, options?: { method?: string }) =>
      options?.method === 'POST' ? Promise.reject(new Error('agent is not connected')) : respond(url)) as never)
    await type(wrapper, 'integrity')
    await wrapper.find('[data-testid="palette-item-action:check:d1"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').text()).toBe('agent is not connected')
    expect(router.push).not.toHaveBeenCalled()
    expect(useCommandPalette().paletteOpen.value).toBe(true)
  })

  it('offers no admin pages or actions to the read-only role', async () => {
    const { wrapper } = await open('user')
    await type(wrapper, 'run')
    expect(wrapper.find('[data-testid^="palette-item-action:run:"]').exists()).toBe(false)
    await type(wrapper, 'users')
    expect(wrapper.find('[data-testid="palette-item-page:/users"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('New policy')
  })

  it('opens the Add agent dialog', async () => {
    const { wrapper } = await open()
    await type(wrapper, 'add agent')
    await wrapper.find('[data-testid="palette-item-action:add-agent"]').trigger('click')
    await flushPromises()
    expect(useAddAgent().addAgentOpen.value).toBe(true)
    expect(useCommandPalette().paletteOpen.value).toBe(false)
    useAddAgent().addAgentOpen.value = false
  })

  it('shows the getting-started checklist again once it was hidden', async () => {
    const onboarding = useOnboardingDismissal()
    onboarding.show()
    let { wrapper } = await open()
    await type(wrapper, 'getting started')
    expect(wrapper.find('[data-testid="palette-item-action:onboarding"]').exists()).toBe(false)
    wrapper.unmount()

    onboarding.dismiss()
    const mounted = await open()
    wrapper = mounted.wrapper
    await type(wrapper, 'getting started')
    await wrapper.find('[data-testid="palette-item-action:onboarding"]').trigger('click')
    await flushPromises()
    expect(onboarding.dismissed.value).toBe(false)
    expect(mounted.router.push).toHaveBeenCalledWith('/')
  })

  it('says so when nothing matches', async () => {
    const { wrapper } = await open()
    await type(wrapper, 'zzzz')
    expect(wrapper.text()).toContain('Nothing matches “zzzz”')
  })
})
