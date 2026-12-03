import { describe, expect, it, vi } from 'vitest'
import { mountPage, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import PolicySheet from './PolicySheet.vue'

vi.mock('@/services/api', async (importActual) => ({
    ...(await importActual<typeof import('@/services/api')>()),
    api: vi.fn(),
}))

describe('PolicySheet defaults', () => {
    it('creates a new policy with the given name, agent and destinations', async () => {
        vi.mocked(api).mockReset().mockImplementation(async (url: string) => {
            if (url.startsWith('/api/v1/destinations?')) {
                return { data: { items: [{ id: 'd1', name: 'Disk', type: 'local', enabled: true }], total: 1 } }
            }
            return { data: {} }
        })
        const { wrapper } = await mountPage(PolicySheet, {
            props: {
                open: true,
                policy: null,
                defaults: { name: 'Daily backup of web-01', agent: { id: 'a1', name: 'web-01' }, destinationIds: ['d1'] },
            },
            stubs: { AsyncCombobox: true },
        })
        expect((wrapper.find('#policy-name').element as HTMLInputElement).value).toBe('Daily backup of web-01')
        expect(wrapper.findComponent({ name: 'AsyncCombobox' }).props('initialLabel')).toBe('web-01')

        await wrapper.find('#source-path-0').setValue('/srv/data')
        await wrapper.find('#repo_password').setValue('long-enough')
        await wrapper.find('#repo_password_confirm').setValue('long-enough')
        await submitForm(wrapper)

        const call = vi.mocked(api).mock.calls.find(([url, opts]) => url === '/api/v1/policies' && opts?.method === 'POST')
        expect(call?.[1]?.body).toMatchObject({
            name: 'Daily backup of web-01',
            agent_id: 'a1',
            destinations: [{ destination_id: 'd1', priority: 1 }],
        })
    })
})
