import { describe, expect, it, vi } from 'vitest'
import { mountPage, submitForm } from '@/test/mount'
import { api } from '@/services/api'
import DestinationSheet from './DestinationSheet.vue'

vi.mock('@/services/api', async (importActual) => ({
    ...(await importActual<typeof import('@/services/api')>()),
    api: vi.fn(),
}))

describe('DestinationSheet defaults', () => {
    it('creates a local destination from the given name, path and agent', async () => {
        vi.mocked(api).mockReset().mockResolvedValue({ data: { id: 'new' } })
        const { wrapper } = await mountPage(DestinationSheet, {
            props: {
                open: true,
                destination: null,
                defaults: { name: 'Local backups', local_path: '/var/backups/arkeep', agent: { id: 'a1', name: 'web-01' } },
            },
            stubs: { AsyncCombobox: true, Tooltip: true, TooltipTrigger: true, TooltipContent: true },
        })
        expect((wrapper.find('#dest-name').element as HTMLInputElement).value).toBe('Local backups')
        expect((wrapper.find('#local-path').element as HTMLInputElement).value).toBe('/var/backups/arkeep')

        await submitForm(wrapper)

        const body = vi.mocked(api).mock.calls.find(([, opts]) => opts?.method === 'POST')?.[1]?.body as Record<string, unknown>
        expect(body).toMatchObject({ name: 'Local backups', type: 'local', retention_agent_id: 'a1' })
        expect(JSON.parse(body.config as string)).toEqual({ path: '/var/backups/arkeep' })
    })
})
