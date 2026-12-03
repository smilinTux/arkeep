import { describe, expect, it } from 'vitest'
import { mountPage } from '@/test/mount'
import type { Destination, Job } from '@/types'
import DestinationOverviewTab from './DestinationOverviewTab.vue'

const destination = {
    id: 'd1',
    name: 'Primary NAS',
    enabled: true,
    maintenance: null,
    repo_size_bytes: 4.4 * 1024 ** 3,
    repo_size_updated_at: '2026-12-01T03:00:00Z',
    repo_initialized_at: '2026-10-01T03:00:00Z',
    retention_enabled: true,
    retention_needs_review: false,
    append_only: false,
    retention_last: 0,
    retention_hourly: 0,
    retention_daily: 7,
    retention_weekly: 4,
    retention_monthly: 12,
    retention_yearly: 0,
    retention_schedule: '0 3 * * *',
    retention_agent_id: 'a1',
    retention_agent_name: 'nas-01',
    check_enabled: true,
    check_schedule: '0 3 * * 0',
    last_check_status: 'succeeded',
    last_check_at: '2026-11-29T03:00:00Z',
    policy_count: 5,
} as unknown as Destination

const job = (id: string, status: string): Job => ({
    id, status, type: 'backup', policy_name: 'web-01 files', agent_name: 'web-01',
    started_at: '2026-12-02T03:00:00Z', ended_at: '2026-12-02T03:02:00Z', created_at: '2026-12-02T03:00:00Z',
} as unknown as Job)

async function mountTab(props: Partial<InstanceType<typeof DestinationOverviewTab>['$props']> = {}) {
    const { wrapper } = await mountPage(DestinationOverviewTab, {
        props: {
            destination, jobs: [job('j1', 'succeeded'), job('j2', 'failed')], jobsLoading: false,
            latestSnapshot: null, snapshotTotal: 23, snapshotsLoading: false, ...props,
        },
        stubs: { RouterLink: true },
    })
    return wrapper
}

describe('DestinationOverviewTab', () => {
    it('sums up size, snapshots, policies and keep rules', async () => {
        const wrapper = await mountTab()
        const text = wrapper.text()
        expect(text).toContain('4.4 GB')
        expect(text).toContain('23')
        expect(text).toContain('5')
        expect(wrapper.findAll('[data-testid="retention-rule"]').map((r) => r.text())).toEqual(['Daily7', 'Weekly4', 'Monthly12'])
        expect(text).toContain('Passed')
    })

    it('lists the recent runs', async () => {
        const wrapper = await mountTab()
        expect(wrapper.findAll('[data-testid="job-run"]')).toHaveLength(2)
    })

    it('links a problem to the tab that fixes it', async () => {
        const wrapper = await mountTab({ destination: { ...destination, retention_needs_review: true } })
        const button = wrapper.findAll('button').find((b) => b.text().includes('Open Retention'))
        expect(button).toBeDefined()
        await button!.trigger('click')
        expect(wrapper.emitted('navigate')).toEqual([['retention']])
    })

    it('says when nothing was backed up yet', async () => {
        const wrapper = await mountTab({ destination: { ...destination, repo_initialized_at: '', repo_size_updated_at: '' } })
        expect(wrapper.find('[data-testid="overview-summary"]').text()).toContain('No backups yet')
        expect(wrapper.text()).toContain('Never')
    })
})
