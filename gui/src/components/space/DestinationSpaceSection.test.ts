import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import DestinationSpaceSection from './DestinationSpaceSection.vue'
import type { DestinationSpace } from '@/types'

const { api, live } = vi.hoisted(() => ({
    api: vi.fn(),
    live: { refresh: null as null | ((o: { quiet?: boolean }) => unknown) },
}))
vi.mock('@/services/api', () => ({ api }))
vi.mock('@/composables/useLiveRefresh', () => ({
    useLiveRefresh: (_concerns: unknown, refresh: (o: { quiet?: boolean }) => unknown) => {
        live.refresh = refresh
    },
}))
// The unovis charts measure text with SVG APIs jsdom lacks.
vi.mock('@unovis/vue', () => {
    const chart = { render: () => null }
    return { VisXYContainer: chart, VisArea: chart, VisAxis: chart, VisGroupedBar: chart, VisLine: chart, VisCrosshair: chart, VisTooltip: chart }
})

const GB = 1024 ** 3
const MB = 1024 ** 2

const space = (over: Partial<DestinationSpace> = {}): { data: DestinationSpace } => ({
    data: {
        stored_bytes: 4 * GB, stored_updated_at: '2026-12-03T02:00:00Z',
        snapshot_count: 12, summary_count: 12, logical_bytes: 32 * GB, data_added: 6 * GB, data_added_packed: 4 * GB,
        dedup_ratio: 8, compression_ratio: 1.5,
        growth: { method: 'history', bytes_per_day: 100 * MB, basis_days: 20 },
        size_history: [
            { at: '2026-11-13T02:00:00Z', size_bytes: 2 * GB },
            { at: '2026-12-03T02:00:00Z', size_bytes: 4 * GB },
        ],
        added_by_day: [
            { day: '2026-12-02', snapshots: 2, logical_bytes: 6 * GB, data_added: 300 * MB, data_added_packed: 200 * MB },
            { day: '2026-12-03', snapshots: 1, logical_bytes: 3 * GB, data_added: 150 * MB, data_added_packed: 100 * MB },
        ],
        policies: [
            { id: 'p-1', name: 'Photo library', snapshot_count: 8, logical_bytes: 24 * GB, data_added: 4 * GB, data_added_packed: 3 * GB, latest_logical_bytes: 3 * GB, latest_at: '2026-12-03T02:00:00Z' },
            { id: '', name: '', snapshot_count: 4, logical_bytes: 8 * GB, data_added: 2 * GB, data_added_packed: 1 * GB, latest_logical_bytes: 2 * GB, latest_at: '2026-11-01T02:00:00Z' },
        ],
        window_days: 90,
        ...over,
    },
})

const mountSection = () => mountPage(DestinationSpaceSection, { props: { destinationId: 'd-1' } })

describe('DestinationSpaceSection', () => {
    beforeEach(() => {
        api.mockReset()
        live.refresh = null
    })

    it('shows the headline figures', async () => {
        api.mockResolvedValue(space())
        const { wrapper } = await mountSection()
        expect(api).toHaveBeenCalledWith('/api/v1/destinations/d-1/space?days=90')
        const text = wrapper.text()
        expect(text).toContain('4 GB') // stored
        expect(text).toContain('32 GB') // if restored
        expect(text).toContain('88%') // saved: 1 - 4/32
        expect(text).toContain('8.0×')
        expect(text).toContain('1.5×')
        expect(text).toContain('All 12 snapshots, restored in full')
        expect(wrapper.find('[data-testid="space-partial"]').exists()).toBe(false)
    })

    it('projects the size and says how the rate was measured', async () => {
        api.mockResolvedValue(space())
        const { wrapper } = await mountSection()
        expect(wrapper.find('[data-testid="space-rate"]').text()).toBe('Growing 100 MB per day')
        const text = wrapper.text()
        expect(text).toContain('In 30 days')
        expect(text).toContain('6.9 GB') // 4 GB + 30 * 100 MB
        expect(text).toContain('12.8 GB') // 4 GB + 90 * 100 MB
        expect(text).toContain('over the last 20 days')
        expect(wrapper.find('[role="img"]').attributes('aria-label')).toContain('projected to reach 6.9 GB in 30 days')
    })

    it('says when there is no growth rate yet or the repository shrinks', async () => {
        api.mockResolvedValueOnce(space({ growth: null }))
        let { wrapper } = await mountSection()
        expect(wrapper.text()).toContain('A projection appears after a day of backups.')
        expect(wrapper.find('[data-testid="space-rate"]').exists()).toBe(false)

        api.mockResolvedValueOnce(space({ growth: { method: 'backups', bytes_per_day: -50 * MB, basis_days: 3 } }))
        ;({ wrapper } = await mountSection())
        expect(wrapper.find('[data-testid="space-rate"]').text()).toBe('Shrinking 50 MB per day')
        expect(wrapper.text()).toContain('over the last 3 days, without pruning')
    })

    it('notes figures that cover only some snapshots', async () => {
        api.mockResolvedValue(space({ summary_count: 9 }))
        const { wrapper } = await mountSection()
        expect(wrapper.find('[data-testid="space-partial"]').text()).toContain('cover 9 of 12 snapshots')
    })

    it('lists the policies using the space, imported snapshots unlinked', async () => {
        api.mockResolvedValue(space())
        const { wrapper } = await mountSection()
        const rows = wrapper.findAll('[data-testid="space-share"]')
        expect(rows).toHaveLength(2)
        expect(rows[0]!.find('a').text()).toBe('Photo library')
        expect(rows[0]!.text()).toContain('75%')
        expect(rows[1]!.find('a').exists()).toBe(false)
        expect(rows[1]!.text()).toContain('Imported snapshots')
    })

    it('reloads for another period and on a live change', async () => {
        api.mockResolvedValue(space())
        const { wrapper } = await mountSection()
        const year = wrapper.findAll('button').find(b => b.text() === '1 year')!
        await year.trigger('click')
        await flushPromises()
        expect(api).toHaveBeenLastCalledWith('/api/v1/destinations/d-1/space?days=365')
        expect(year.attributes('aria-pressed')).toBe('true')

        api.mockClear()
        await live.refresh?.({ quiet: true })
        expect(api).toHaveBeenCalledWith('/api/v1/destinations/d-1/space?days=365')
    })

    it('shows an error when the figures cannot load', async () => {
        api.mockRejectedValue(new Error('boom'))
        const { wrapper } = await mountSection()
        expect(wrapper.text()).toContain('Could not load the storage figures.')
    })

    it('says so instead of drawing a chart from one measurement', async () => {
        api.mockResolvedValue(space({ size_history: [{ at: '2026-12-03T02:00:00Z', size_bytes: 4 * GB }], growth: null }))
        const { wrapper } = await mountSection()
        expect(wrapper.find('[data-testid="space-one-sample"]').text()).toBe('Measured once so far, at 4 GB. The chart fills in as backups run.')
    })

    it('shows an unmeasured repository without numbers', async () => {
        api.mockResolvedValue(space({ stored_bytes: 0, stored_updated_at: '', dedup_ratio: 0, size_history: [], growth: null }))
        const { wrapper } = await mountSection()
        expect(wrapper.text()).toContain('Not measured yet.')
        expect(wrapper.text()).toContain('No size measured yet.')
    })
})
