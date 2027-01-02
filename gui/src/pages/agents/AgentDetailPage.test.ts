import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import { api } from '@/services/api'
import type { Agent, User } from '@/types'
import AgentDetailPage from './AgentDetailPage.vue'

vi.mock('@/services/api', () => ({
  api: vi.fn(),
  apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

// The page reads the agent's ID from the route.
vi.mock('vue-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRoute: () => ({ params: { id: 'a1' }, query: {} }),
}))

// The WebSocket client is replaced: tests deliver change messages by hand.
const changeHandlers = vi.hoisted(() => new Set<(msg: unknown) => void>())
vi.mock('@/services/websocket', async () => {
  const { ref } = await import('vue')
  return {
    CHANGES_TOPIC: 'changes',
    ADMIN_CHANGES_TOPIC: 'changes:admin',
    liveUpdatesUnavailable: ref(false),
    wsClient: {
      subscribe: (topic: string, handler: (msg: unknown) => void) => {
        if (topic === 'changes') changeHandlers.add(handler)
        return () => changeHandlers.delete(handler)
      },
      onReconnect: () => () => {},
    },
  }
})

const agent: Agent = {
  id: 'a1',
  name: 'nas',
  hostname: 'nas',
  os: 'linux',
  arch: 'amd64',
  status: 'online',
  version: '0.13.0',
  restic_version: '0.19.1',
  rclone_version: '1.76.0',
  docker_available: false,
  restore_test_available: true,
  identity_bound: true,
  last_seen_at: '2026-11-23T09:00:00Z',
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-11-23T09:00:00Z',
}

// mountWith mounts the page for an admin, with the agent the API returns.
async function mountWith(a: Agent) {
  vi.mocked(api).mockImplementation(async (url: string) => {
    if (url.includes('/jobs')) return { data: { items: [], total: 0 } }
    if (url.includes('/policies')) {
      return {
        data: {
          items: [
            { id: 'p1', name: 'nas files', agent_id: 'a1', schedule: '0 3 * * *', enabled: true, recent_jobs: [] },
            { id: 'p2', name: 'web files', agent_id: 'a2', schedule: '0 3 * * *', enabled: true, recent_jobs: [] },
          ],
          total: 2,
        },
      }
    }
    return { data: a }
  })
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
  const { wrapper } = await mountPage(AgentDetailPage, {
    pinia,
    stubs: { VisXYContainer: true, VisArea: true, VisAxis: true, AgentSheet: true, AgentDeleteDialog: true, RouterLink: true },
  })
  return wrapper
}

describe('AgentDetailPage', () => {
  beforeEach(() => {
    vi.mocked(api).mockReset()
    changeHandlers.clear()
  })

  it('shows the versions of the embedded restic and rclone next to the agent version', async () => {
    const wrapper = await mountWith(agent)
    const indicator = wrapper.find('[data-testid="agent-tools-indicator"]')
    expect(indicator.exists()).toBe(true)
    expect(indicator.attributes('aria-label')).toBe('Embedded restic 0.19.1, rclone 1.76.0')
  })

  it('lets a long version wrap inside its card', async () => {
    const wrapper = await mountWith({ ...agent, version: '0.13.2+build.0123456789abcdef' })
    const card = wrapper.get('[data-testid="agent-version"]')
    expect(card.text()).toContain('0.13.2+build.0123456789abcdef')
    // A grid item is as wide as its content unless it may shrink, and the
    // version is one word: without these it overflows a phone wide card.
    expect(card.classes()).toContain('min-w-0')
    expect(card.get('dd').classes()).toEqual(expect.arrayContaining(['min-w-0', 'flex-wrap']))
    expect(card.get('dd span').classes()).toContain('break-all')
  })

  it('shows no indicator for an agent that does not report them', async () => {
    const wrapper = await mountWith({ ...agent, restic_version: '', rclone_version: '' })
    expect(wrapper.text()).toContain('0.13.0')
    expect(wrapper.find('[data-testid="agent-tools-indicator"]').exists()).toBe(false)
  })

  it('refreshes the recent jobs when a job changes, and the agent when it changes', async () => {
    await mountWith(agent)
    vi.useFakeTimers()
    try {
      const calls = (path: string) => vi.mocked(api).mock.calls.filter(([url]) => String(url).includes(path)).length
      const change = async (type: string, id: string) => {
        for (const handler of changeHandlers) handler({ type: 'change', topic: 'changes', payload: { type, id } })
        await vi.advanceTimersByTimeAsync(1_000)
      }
      const jobs = calls('/jobs')
      const agents = calls('/agents/a1')

      await change('jobs', 'j1')
      expect(calls('/jobs')).toBe(jobs + 1)
      expect(calls('/agents/a1')).toBe(agents)

      await change('agents', 'another')
      expect(calls('/agents/a1')).toBe(agents)
      await change('agents', 'a1')
      expect(calls('/agents/a1')).toBe(agents + 1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('lists the policies that back up this agent on its Overview', async () => {
    const wrapper = await mountWith(agent)
    const rows = wrapper.findAll('[data-testid="agent-policy"]')
    expect(rows).toHaveLength(1)
    const link = rows[0]!.findComponent({ name: 'RouterLink' })
    expect(link.props('to')).toEqual({ name: 'policy-detail', params: { id: 'p1' } })
  })
})
