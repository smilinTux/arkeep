import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from '@/test/mount'
import { api } from '@/services/api'
import type { Destination } from '@/types'
import DestinationRetentionOptionsSummary from './DestinationRetentionOptionsSummary.vue'

vi.mock('@/services/api', async (importActual) => ({
    ...(await importActual<typeof import('@/services/api')>()),
    api: vi.fn(),
}))

const base = {
    id: 'd1', retention_within: '', retention_within_hourly: '', retention_within_daily: '',
    retention_within_weekly: '', retention_within_monthly: '', retention_within_yearly: '',
    retention_keep_tags: [], prune_schedule: '', prune_max_unused: '',
    last_prune_at: '', last_prune_status: '', last_prune_job_id: '',
} as unknown as Destination

async function mount(destination: Partial<Destination>, isAdmin = true) {
    const { wrapper } = await mountPage(DestinationRetentionOptionsSummary, {
        props: { destination: { ...base, ...destination } as Destination, isAdmin },
        stubs: { RouterLink: true },
    })
    return wrapper
}

describe('DestinationRetentionOptionsSummary', () => {
    beforeEach(() => {
        vi.mocked(api).mockReset().mockResolvedValue({ data: { job_id: 'j1' } })
    })

    it('says the sweep prunes when there is no prune schedule', async () => {
        const wrapper = await mount({})
        expect(wrapper.text()).toContain('With every retention run')
        expect(wrapper.find('[data-testid="run-prune"]').exists()).toBe(false)
    })

    it('shows the options and the last prune', async () => {
        const wrapper = await mount({
            retention_within_daily: '30d', retention_keep_tags: ['keep'], prune_schedule: '0 4 * * 0',
            prune_max_unused: '10%', last_prune_status: 'failed', last_prune_at: '2026-01-04T04:00:00Z', last_prune_job_id: 'j0',
        })
        const text = wrapper.text()
        expect(text).toContain('Daily within')
        expect(text).toContain('30d')
        expect(text).toContain('keep')
        expect(text).toContain('10%')
        expect(text).toContain('Failed')
    })

    it('runs a prune now and reports it', async () => {
        const wrapper = await mount({ prune_schedule: '0 4 * * 0' })
        await wrapper.find('[data-testid="run-prune"]').trigger('click')
        await vi.waitFor(() => expect(wrapper.emitted('triggered')).toBeTruthy())
        expect(api).toHaveBeenCalledWith('/api/v1/destinations/d1/trigger-prune', { method: 'POST' })
    })

    it('reports a refused prune', async () => {
        vi.mocked(api).mockRejectedValue(new Error('nope'))
        const wrapper = await mount({ prune_schedule: '0 4 * * 0' })
        await wrapper.find('[data-testid="run-prune"]').trigger('click')
        await vi.waitFor(() => expect(wrapper.emitted('error')).toBeTruthy())
    })

    it('hides the prune button from a non-admin', async () => {
        const wrapper = await mount({ prune_schedule: '0 4 * * 0' }, false)
        expect(wrapper.find('[data-testid="run-prune"]').exists()).toBe(false)
    })
})
