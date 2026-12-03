import { describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { Destination, User } from '@/types'
import DestinationSettingsTab from './DestinationSettingsTab.vue'

const destination = {
    id: 'd1',
    type: 'sftp',
    config: JSON.stringify({ host: 'nas-01', port: '22', user: 'backup', path: '/srv/restic' }),
    enabled: true,
    append_only: false,
    repo_initialized_at: '2026-10-01T03:00:00Z',
    has_repo_password: false,
    retention_agent_name: 'nas-01',
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-11-01T00:00:00Z',
} as unknown as Destination

async function mountAs(role: 'admin' | 'user') {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
    const { wrapper } = await mountPage(DestinationSettingsTab, {
        pinia, props: { destination, typeLabel: 'SFTP' }, stubs: { DestinationRepairSection: true },
    })
    return wrapper
}

describe('DestinationSettingsTab', () => {
    it('shows where the repository is stored', async () => {
        const wrapper = await mountAs('user')
        expect(wrapper.text()).toContain('backup@nas-01:22:/srv/restic')
        expect(wrapper.text()).toContain('Set by each policy')
    })

    it('asks the page to confirm the actions of the danger zone', async () => {
        const wrapper = await mountAs('admin')
        await wrapper.find('[data-testid="settings-reset-repository"]').trigger('click')
        await wrapper.find('[data-testid="settings-delete"]').trigger('click')
        await wrapper.find('[data-testid="settings-edit"]').trigger('click')
        expect(wrapper.emitted('resetRepository')).toHaveLength(1)
        expect(wrapper.emitted('delete')).toHaveLength(1)
        expect(wrapper.emitted('edit')).toHaveLength(1)
    })

    it('keeps the danger zone and repairs from the read-only role', async () => {
        const wrapper = await mountAs('user')
        expect(wrapper.find('[data-testid="danger-zone"]').exists()).toBe(false)
        expect(wrapper.findComponent({ name: 'DestinationRepairSection' }).exists()).toBe(false)
    })
})
