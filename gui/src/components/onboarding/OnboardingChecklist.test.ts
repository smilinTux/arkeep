import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { mountPage } from '@/test/mount'
import { api } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingDismissal } from '@/lib/onboarding'
import { useAddAgent } from '@/composables/useAddAgent'
import type { User } from '@/types'
import OnboardingChecklist from './OnboardingChecklist.vue'

vi.mock('@/services/api', async (importActual) => ({
    ...(await importActual<typeof import('@/services/api')>()),
    api: vi.fn(),
}))

const { live, openOnMount } = vi.hoisted(() => ({
    live: { refresh: null as null | (() => unknown) },
    // The open prop of each sheet when it mounted, by sheet name.
    openOnMount: {} as Record<string, boolean>,
}))
vi.mock('@/composables/useLiveRefresh', () => ({
    useLiveRefresh: (_concerns: unknown, refresh: () => unknown) => {
        live.refresh = refresh
        return {}
    },
}))

// The sheets are replaced by stubs that show the props they were given.
function sheetStub(name: string) {
    return {
        // The async component loader takes .default of an ES module only.
        __esModule: true,
        default: defineComponent({
            name,
            props: ['open', 'defaults', 'snapshot', 'policy', 'destination'],
            setup: (props) => {
                openOnMount[name] = props.open
                return () => h('div', { 'data-testid': name, 'data-open': String(props.open) })
            },
        }),
    }
}
vi.mock('@/components/policies/PolicySheet.vue', () => sheetStub('PolicySheet'))
vi.mock('@/components/destinations/DestinationSheet.vue', () => sheetStub('DestinationSheet'))
vi.mock('@/components/snapshots/RestoreSheet.vue', () => sheetStub('RestoreSheet'))

type Counts = { agent: number; destination: number; policy: number; backup: number; restore: number }
let counts: Counts
let lastBackup: Record<string, unknown> | null

function page(total: number, item: Record<string, unknown> | null) {
    return { data: { items: total > 0 && item ? [item] : [], total } }
}

function respond(url: string, opts?: { method?: string }) {
    if (opts?.method === 'POST' && url === '/api/v1/policies/p1/trigger') return Promise.resolve({ data: { job_id: 'j9' } })
    if (url.startsWith('/api/v1/agents?')) return Promise.resolve(page(counts.agent, { id: 'a1', name: 'web-01' }))
    if (url.startsWith('/api/v1/destinations?')) return Promise.resolve(page(counts.destination, { id: 'd1', name: 'Disk' }))
    if (url.startsWith('/api/v1/policies?')) return Promise.resolve(page(counts.policy, { id: 'p1', name: 'Nightly' }))
    if (url.startsWith('/api/v1/jobs?type=backup&status=succeeded')) return Promise.resolve(page(counts.backup, { id: 'j1' }))
    if (url.startsWith('/api/v1/jobs?type=restore&status=succeeded')) return Promise.resolve(page(counts.restore, { id: 'j2' }))
    if (url.startsWith('/api/v1/jobs?type=backup')) return Promise.resolve(page(lastBackup ? 1 : 0, lastBackup))
    if (url.startsWith('/api/v1/snapshots?')) return Promise.resolve(page(1, { id: 's1', restic_snapshot_id: 'abcdef12' }))
    return Promise.reject(new Error(`unexpected ${url}`))
}

async function mountAs(role: 'admin' | 'user' = 'admin') {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
    return mountPage(OnboardingChecklist, { pinia })
}

const step = (w: Awaited<ReturnType<typeof mountAs>>['wrapper'], id: string) => w.find(`[data-testid="onboarding-step-${id}"]`)

describe('OnboardingChecklist', () => {
    beforeEach(() => {
        counts = { agent: 0, destination: 0, policy: 0, backup: 0, restore: 0 }
        lastBackup = null
        live.refresh = null
        window.localStorage.clear()
        useOnboardingDismissal().show()
        vi.mocked(api).mockReset().mockImplementation(respond as never)
    })

    it('fetches nothing and shows nothing for a user who is not an admin', async () => {
        const { wrapper } = await mountAs('user')
        expect(wrapper.find('[data-testid="onboarding"]').exists()).toBe(false)
        expect(api).not.toHaveBeenCalled()
    })

    it('leads an empty server to its first agent, with later steps waiting', async () => {
        const { wrapper } = await mountAs()
        expect(wrapper.text()).toContain('Get started with Arkeep')
        expect(wrapper.find('[data-testid="onboarding-progress"]').text()).toBe('0 of 5 done')
        expect(step(wrapper, 'agent').attributes('aria-current')).toBe('step')
        expect(step(wrapper, 'destination').find('button').text()).toBe('Add destination')
        expect(step(wrapper, 'policy').text()).toContain('Needs an agent and a destination first.')
        expect(step(wrapper, 'backup').text()).toContain('Needs a policy first.')
        expect(step(wrapper, 'restore').text()).toContain('Needs a successful backup first.')
    })

    it('opens the Add agent dialog for the first step', async () => {
        const { wrapper } = await mountAs()
        await step(wrapper, 'agent').find('button').trigger('click')
        expect(useAddAgent().addAgentOpen.value).toBe(true)
        useAddAgent().addAgentOpen.value = false
    })

    it('opens the destination form filled in for a local disk', async () => {
        counts.agent = 1
        const { wrapper } = await mountAs()
        await step(wrapper, 'destination').find('button').trigger('click')
        await flushPromises()
        const sheet = wrapper.findComponent({ name: 'DestinationSheet' })
        expect(sheet.props('open')).toBe(true)
        expect(sheet.props('defaults')).toEqual({ name: 'Local backups', local_path: '/var/backups/arkeep', agent: { id: 'a1', name: 'web-01' } })
    })

    it('opens the policy form with the agent and destination of the earlier steps', async () => {
        counts = { ...counts, agent: 1, destination: 1 }
        const { wrapper } = await mountAs()
        expect(wrapper.find('[data-testid="onboarding-progress"]').text()).toBe('2 of 5 done')
        expect(step(wrapper, 'policy').attributes('aria-current')).toBe('step')
        await step(wrapper, 'policy').find('button').trigger('click')
        await flushPromises()
        expect(wrapper.findComponent({ name: 'PolicySheet' }).props('defaults')).toEqual({
            name: 'Daily backup of web-01',
            agent: { id: 'a1', name: 'web-01' },
            destinationIds: ['d1'],
        })
    })

    it('runs the first backup and opens its job', async () => {
        counts = { ...counts, agent: 1, destination: 1, policy: 1 }
        const { wrapper, router } = await mountAs()
        await step(wrapper, 'backup').find('button').trigger('click')
        await flushPromises()
        expect(api).toHaveBeenCalledWith('/api/v1/policies/p1/trigger', { method: 'POST' })
        expect(router.push).toHaveBeenCalledWith('/jobs/j9')
    })

    it('shows a backup on its way instead of a second run button', async () => {
        counts = { ...counts, agent: 1, destination: 1, policy: 1 }
        lastBackup = { id: 'j5', status: 'running' }
        const { wrapper } = await mountAs()
        const backup = step(wrapper, 'backup')
        expect(backup.find('[data-testid="onboarding-backup-state"]').text()).toBe('Backup running')
        expect(backup.find('a').attributes('href')).toBe('/jobs/j5')
        expect(backup.find('button').exists()).toBe(false)
    })

    it('offers to run again after a failed first backup', async () => {
        counts = { ...counts, agent: 1, destination: 1, policy: 1 }
        lastBackup = { id: 'j5', status: 'failed' }
        const { wrapper } = await mountAs()
        expect(step(wrapper, 'backup').text()).toContain('The backup failed')
        expect(step(wrapper, 'backup').find('button').text()).toBe('Run again')
    })

    it('opens the restore form on the latest snapshot', async () => {
        counts = { agent: 1, destination: 1, policy: 1, backup: 1, restore: 0 }
        const { wrapper } = await mountAs()
        await step(wrapper, 'restore').find('button').trigger('click')
        await flushPromises()
        const sheet = wrapper.findComponent({ name: 'RestoreSheet' })
        expect(sheet.props('snapshot')).toMatchObject({ id: 's1' })
        expect(sheet.props('open')).toBe(true)
        // It mounted closed: the sheet fills its form when it opens.
        expect(openOnMount.RestoreSheet).toBe(false)
    })

    it('stays hidden on a server that was set up already', async () => {
        counts = { agent: 2, destination: 1, policy: 3, backup: 9, restore: 1 }
        const { wrapper } = await mountAs()
        expect(wrapper.find('[data-testid="onboarding"]').exists()).toBe(false)
    })

    it('celebrates the last step done while it is shown, then hides on request', async () => {
        counts = { agent: 1, destination: 1, policy: 1, backup: 1, restore: 0 }
        const { wrapper } = await mountAs()
        counts.restore = 1
        await live.refresh!()
        await flushPromises()
        expect(wrapper.text()).toContain('You are all set')
        expect(wrapper.find('ol').exists()).toBe(false)
        await wrapper.find('[data-testid="onboarding-finish"]').trigger('click')
        expect(wrapper.find('[data-testid="onboarding"]').exists()).toBe(false)
    })

    it('hides when dismissed, and comes back when asked for', async () => {
        const { wrapper } = await mountAs()
        await wrapper.find('[data-testid="onboarding-dismiss"]').trigger('click')
        expect(wrapper.find('[data-testid="onboarding"]').exists()).toBe(false)
        expect(window.localStorage.getItem('arkeep:onboarding-dismissed')).toBe('1')

        useOnboardingDismissal().show()
        await flushPromises()
        expect(wrapper.find('[data-testid="onboarding"]').exists()).toBe(true)
    })
})
