import { describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { i18n } from '@/i18n'
import SettingsPage from './SettingsPage.vue'

const Section = { render: () => null }
const names = ['settings-oidc', 'settings-smtp', 'settings-notifications', 'settings-logs',
  'settings-jobs-queue', 'settings-snapshot-sync', 'settings-api-tokens', 'settings-server-backup']

async function mountAt(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{
      path: '/settings',
      component: SettingsPage,
      children: names.map((name) => ({ path: name.replace('settings-', ''), name, component: Section })),
    }],
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount({ template: '<RouterView />' }, { global: { plugins: [router, i18n] } })
  await flushPromises()
  return { wrapper, router }
}

describe('SettingsPage', () => {
  it('offers the sections as a select for phones, on the current one', async () => {
    const { wrapper } = await mountAt('/settings/smtp')
    const select = wrapper.get('select[data-testid="settings-section"]')
    expect(select.findAll('option')).toHaveLength(names.length)
    expect((select.element as HTMLSelectElement).value).toBe('settings-smtp')
  })

  it('opens the section chosen in the select', async () => {
    const { wrapper, router } = await mountAt('/settings/oidc')
    await wrapper.get('select[data-testid="settings-section"]').setValue('settings-api-tokens')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('settings-api-tokens')
  })

  it('keeps the side navigation for wide screens', async () => {
    const { wrapper } = await mountAt('/settings/oidc')
    const nav = wrapper.get('aside')
    expect(nav.classes()).toEqual(expect.arrayContaining(['hidden', 'md:block']))
    expect(nav.findAll('a')).toHaveLength(names.length)
  })
})
