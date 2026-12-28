import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage, settle } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'
import SnapshotsPage from './SnapshotsPage.vue'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({
    api,
    apiErrorMessage: (_e: unknown, fallback: string) => fallback,
}))
vi.mock('@/composables/useLiveRefresh', () => ({ useLiveRefresh: () => {} }))

const STUBS = { RouterLink: true, AsyncCombobox: true, RestoreSheet: true, SnapshotDetailsSheet: true }

function group(policy: string | null, host: string, lastAt: string, count: number) {
    const timeline = Array(30).fill(0)
    timeline[29] = 1
    return {
        policy_id: policy,
        policy_name: policy ? `policy-${policy}` : '',
        policy_deleted: false,
        hostname: host,
        count,
        size_bytes: 1024 * count,
        first_at: '2026-01-01T00:00:00Z',
        last_at: lastAt,
        timeline,
    }
}

const GROUPS = {
    data: {
        items: [
            group('p1', 'web-01', '2026-03-10T10:00:00Z', 12),
            group('p2', 'db-01', '2026-03-09T10:00:00Z', 3),
            group('p1', 'web-02', '2026-03-08T10:00:00Z', 4),
            group(null, 'laptop-ana', '2026-02-01T10:00:00Z', 1),
        ],
        timeline_from: '2026-02-09T00:00:00Z',
        timeline_days: 30,
    },
}

function snapshot(id: string) {
    return {
        id, policy_id: 'p1', policy_name: 'policy-p1', destination_id: 'd1', destination_name: 'local-disk',
        destination_type: 'local', destination_deleted: false, repo_password_required: false, agent_id: 'a1',
        agent_name: 'web-01', job_id: null, restic_snapshot_id: `${id}abcdef0123`, size_bytes: 2048, tags: '[]',
        hostname: 'web-01', is_imported: false, created_at: '2026-03-10T10:00:00Z', summary: null,
    }
}

// sent returns the query of the last request to path.
function sent(path: string): URLSearchParams {
    const call = api.mock.calls.map(([url]) => url as string).filter((u) => u.startsWith(path + '?')).at(-1)!
    return new URLSearchParams(call.slice(call.indexOf('?') + 1))
}

describe('SnapshotsPage', () => {
    beforeEach(() => {
        api.mockReset().mockImplementation((url: string) => {
            if (url.startsWith('/api/v1/snapshots/groups?')) return Promise.resolve(GROUPS)
            if (url.startsWith('/api/v1/snapshots?')) {
                return Promise.resolve({ data: { items: [snapshot('s1'), snapshot('s2')], total: 12 } })
            }
            return Promise.resolve({ data: { name: `name of ${url.split('/').pop()}` } })
        })
    })

    it('groups snapshots by policy and then host, with counts and a timeline', async () => {
        const { wrapper } = await mountPage(SnapshotsPage, { path: '/snapshots', stubs: STUBS })

        const params = sent('/api/v1/snapshots/groups')
        expect(params.get('timeline_days')).toBe('30')
        expect(params.get('timeline_from')).toBeTruthy()

        const policies = wrapper.findAll('[data-testid="snapshot-policy-group"]')
        expect(policies).toHaveLength(3)
        // The policy name links to the policy (RouterLink is stubbed, so it has no text).
        expect(policies[0]!.find('h2').findComponent({ name: 'RouterLink' }).props('to'))
            .toEqual({ name: 'policy-detail', params: { id: 'p1' } })
        expect(policies[0]!.findAll('[data-testid="group-host"]').map((h) => h.text())).toEqual(['web-01', 'web-02'])
        expect(policies[0]!.text()).toContain('2 hosts')
        expect(policies[0]!.text()).toContain('16 snapshots')
        // Snapshots of no policy come last.
        expect(policies[2]!.find('h2').text()).toBe('No policy')

        const timeline = policies[0]!.find('[data-testid="snapshot-timeline"]')
        expect(timeline.attributes('role')).toBe('img')
        expect(timeline.attributes('aria-label')).toBe('Last 30 days: 1 snapshot')
        expect(wrapper.find('[data-testid="snapshots-summary"]').text()).toContain('20 snapshots')
    })

    it('loads the newest snapshots of a group when it is opened', async () => {
        const { wrapper } = await mountPage(SnapshotsPage, { path: '/snapshots', stubs: STUBS })

        const first = wrapper.findAll('[data-testid="snapshot-group"]')[0]!
        await first.find('button').trigger('click')
        await flushPromises()

        const params = sent('/api/v1/snapshots')
        expect(params.get('policy_id')).toBe('p1')
        expect(params.get('hostname')).toBe('web-01')
        expect(params.get('limit')).toBe('10')
        expect(first.findAll('[data-testid="group-snapshot"]')).toHaveLength(2)
        expect(first.find('[data-testid="group-show-all"]').exists()).toBe(true)
    })

    it('opens the list view with the filters of the URL', async () => {
        const { wrapper } = await mountPage(SnapshotsPage, {
            path: '/snapshots?view=list&policy_id=none&hostname=laptop-ana',
            stubs: STUBS,
        })

        const params = sent('/api/v1/snapshots')
        expect(params.get('policy_id')).toBe('none')
        expect(params.get('hostname')).toBe('laptop-ana')
        expect(api.mock.calls.some(([url]) => (url as string).startsWith('/api/v1/snapshots/groups'))).toBe(false)
        expect(wrapper.find('[data-testid="view-list"]').attributes('aria-pressed')).toBe('true')
        expect(wrapper.text()).toContain('Host: laptop-ana')

        // Removing the host filter keeps the list view and sends the rest.
        await wrapper.find('[data-testid="clear-host"]').trigger('click')
        await flushPromises()
        expect(sent('/api/v1/snapshots').get('hostname')).toBeNull()
        expect(sent('/api/v1/snapshots').get('policy_id')).toBe('none')
    })

    it('keeps the view and filters in the URL', async () => {
        const { wrapper, router } = await mountPage(SnapshotsPage, { path: '/snapshots?destination_id=d1', stubs: STUBS })
        expect(sent('/api/v1/snapshots/groups').get('destination_id')).toBe('d1')

        await wrapper.find('[data-testid="view-list"]').trigger('click')
        await flushPromises()
        expect(router.currentRoute.value.query).toEqual({ view: 'list', destination_id: 'd1' })
        expect(sent('/api/v1/snapshots').get('destination_id')).toBe('d1')
    })

    it('shows a way out when no snapshot matches the filters', async () => {
        api.mockImplementation((url: string) => url.startsWith('/api/v1/snapshots/groups?')
            ? Promise.resolve({ data: { items: [], timeline_from: '2026-02-09T00:00:00Z', timeline_days: 30 } })
            : Promise.resolve({ data: { name: 'x' } }))
        const { wrapper } = await mountPage(SnapshotsPage, { path: '/snapshots?hostname=db-09', stubs: STUBS })

        expect(wrapper.text()).toContain('No snapshots match these filters')
        await wrapper.findAll('button').find((b) => b.text() === 'Clear filters')!.trigger('click')
        await flushPromises()
        expect(sent('/api/v1/snapshots/groups').get('hostname')).toBeNull()
    })

    it('removes the checked snapshots from the list after confirming', async () => {
        api.mockImplementation(() => Promise.resolve({ data: { items: [snapshot('s1'), snapshot('s2'), snapshot('s3')], total: 3 } }))
        const pinia = createPinia()
        setActivePinia(pinia)
        useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
        const { wrapper } = await mountPage(SnapshotsPage, { path: '/snapshots?view=list', pinia, stubs: STUBS })

        const boxes = wrapper.findAll('[data-testid="select-row"]')
        await boxes[0]!.trigger('click')
        await boxes[2]!.trigger('click')
        await settle()
        await wrapper.get('[data-testid="bulk-delete"]').trigger('click')
        await settle()
        // The dialog says the data stays in the repository.
        expect(wrapper.text()).toContain('Delete 2 snapshots?')
        expect(wrapper.text()).toContain('Their data stays in the repository')

        await wrapper.get('[data-testid="confirm-bulk-delete"]').trigger('click')
        await settle()
        expect(api).toHaveBeenCalledWith('/api/v1/snapshots/s1', { method: 'DELETE' })
        expect(api).toHaveBeenCalledWith('/api/v1/snapshots/s3', { method: 'DELETE' })
        expect(api).not.toHaveBeenCalledWith('/api/v1/snapshots/s2', expect.anything())
    })
})
