import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mountPage } from '@/test/mount'
import PolicySpaceSection from './PolicySpaceSection.vue'
import type { PolicySpace } from '@/types'

const { api } = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock('@/services/api', () => ({ api }))
vi.mock('@/composables/useLiveRefresh', () => ({ useLiveRefresh: () => {} }))
vi.mock('@unovis/vue', () => {
    const chart = { render: () => null }
    return { VisXYContainer: chart, VisArea: chart, VisAxis: chart, VisGroupedBar: chart, VisLine: chart, VisCrosshair: chart, VisTooltip: chart }
})

const MB = 1024 ** 2

const space = (over: Partial<PolicySpace> = {}): { data: PolicySpace } => ({
    data: {
        snapshot_count: 6, summary_count: 6, logical_bytes: 600 * MB, data_added: 120 * MB, data_added_packed: 60 * MB,
        dedup_ratio: 10, compression_ratio: 2,
        growth: { method: 'backups', bytes_per_day: 2 * MB, basis_days: 10 },
        backups: [
            { at: '2026-12-01T02:00:00Z', destination_id: 'nas', destination_name: 'Primary NAS', logical_bytes: 100 * MB, data_added: 20 * MB, data_added_packed: 10 * MB, has_summary: true },
            { at: '2026-12-02T02:00:00Z', destination_id: 'nas', destination_name: 'Primary NAS', logical_bytes: 100 * MB, data_added: 4 * MB, data_added_packed: 2 * MB, has_summary: true },
        ],
        added_by_day: [{ day: '2026-12-02', snapshots: 1, logical_bytes: 100 * MB, data_added: 4 * MB, data_added_packed: 2 * MB }],
        destinations: [
            { id: 'nas', name: 'Primary NAS', snapshot_count: 4, logical_bytes: 400 * MB, data_added: 80 * MB, data_added_packed: 40 * MB, latest_logical_bytes: 110 * MB, latest_at: '2026-12-02T02:00:00Z' },
            { id: 'usb', name: 'USB disk', snapshot_count: 2, logical_bytes: 200 * MB, data_added: 40 * MB, data_added_packed: 20 * MB, latest_logical_bytes: 100 * MB, latest_at: '2026-11-30T02:00:00Z' },
        ],
        window_days: 90,
        ...over,
    },
})

describe('PolicySpaceSection', () => {
    beforeEach(() => api.mockReset())

    it('shows the source size, what is stored and what is saved', async () => {
        api.mockResolvedValue(space())
        const { wrapper } = await mountPage(PolicySpaceSection, { props: { policyId: 'p-1' } })
        expect(api).toHaveBeenCalledWith('/api/v1/policies/p-1/space?days=90')
        const text = wrapper.text()
        expect(text).toContain('110 MB') // newest snapshot over all destinations
        expect(text).toContain('60 MB')
        expect(text).toContain('Across 2 destinations')
        expect(text).toContain('90%') // 1 - 60/600
        expect(text).toContain('10×')
        expect(text).toContain('6 MB') // average added per backup: (10 + 2) / 2
        expect(text).toContain('compressed 2.0×')
        expect(wrapper.find('[data-testid="space-rate"]').text()).toBe('2 MB per day, about 60 MB a month')
        const rows = wrapper.findAll('[data-testid="space-share"]')
        expect(rows.map(r => r.find('a').text())).toEqual(['Primary NAS', 'USB disk'])
    })

    it('says when the policy has no snapshots yet', async () => {
        api.mockResolvedValue(space({ snapshot_count: 0, summary_count: 0, destinations: [], backups: [] }))
        const { wrapper } = await mountPage(PolicySpaceSection, { props: { policyId: 'p-1' } })
        expect(wrapper.text()).toContain('No snapshots yet.')
        expect(wrapper.find('[data-testid="space-share"]').exists()).toBe(false)
    })
})
