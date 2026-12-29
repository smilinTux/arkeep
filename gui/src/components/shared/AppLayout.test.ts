import { describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView, useRoute } from 'vue-router'
import { i18n } from '@/i18n'
import { mountPage } from '@/test/mount'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'
import AppLayout from './AppLayout.vue'

// mountAs mounts the layout for a signed-in user of the given role, with the
// sidebar, the bell and the running jobs indicator stubbed (they load data of
// their own).
async function mountAs(role: 'admin' | 'user') {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role } as User
  const { wrapper } = await mountPage(AppLayout, {
    pinia,
    stubs: { AppSidebar: true, NotificationBell: true, RunningJobsIndicator: true, SidebarProvider: false },
  })
  return wrapper
}

describe('AppLayout', () => {
  it('shows the notification bell to administrators', async () => {
    const wrapper = await mountAs('admin')
    expect(wrapper.findComponent({ name: 'NotificationBell' }).exists()).toBe(true)
  })

  it('hides it from the read-only user role, who never gets in-app notifications', async () => {
    const wrapper = await mountAs('user')
    expect(wrapper.findComponent({ name: 'NotificationBell' }).exists()).toBe(false)
  })

  it('shows the running jobs to every role', async () => {
    for (const role of ['admin', 'user'] as const) {
      const wrapper = await mountAs(role)
      expect(wrapper.findComponent({ name: 'RunningJobsIndicator' }).exists()).toBe(true)
    }
  })
})

describe('AppLayout page view', () => {
  // A detail page that, like the real ones, reads its id once at setup.
  const DetailPage = defineComponent({
    setup() {
      const id = useRoute().params.id as string
      return () => h('p', { class: 'detail' }, `object ${id}`)
    },
  })
  const ListPage = defineComponent({
    setup() {
      const created = ++listCreated
      return () => h('p', { class: 'list' }, `list ${created} ${String(useRoute().query.page ?? '')}`)
    },
  })
  let listCreated = 0

  // The detail routes of the app whose pages read their id once.
  const SECTIONS = ['agents', 'policies', 'destinations'] as const

  async function mountWithRouter(start = '/policies/a') {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{
        path: '/',
        component: AppLayout,
        children: SECTIONS.map((section) => ({
          path: section,
          children: [
            { path: '', name: section, component: ListPage },
            { path: ':id', name: `${section}-detail`, component: DetailPage },
          ],
        })),
      }],
    })
    await router.push(start)
    await router.isReady()
    const wrapper = mount({ render: () => h(RouterView) }, {
      global: { plugins: [router, i18n, pinia], stubs: { AppSidebar: true, NotificationBell: true } },
    })
    await flushPromises()
    return { wrapper, router }
  }

  it.each(SECTIONS)('shows the new object when only the id changes (%s)', async (section) => {
    const { wrapper, router } = await mountWithRouter(`/${section}/a`)
    expect(wrapper.find('.detail').text()).toBe('object a')

    await router.push(`/${section}/b`)
    await flushPromises()
    expect(wrapper.find('.detail').text()).toBe('object b')
  })

  it.each(SECTIONS)('shows the new object when a link from a tab opens another one (%s)', async (section) => {
    const { wrapper, router } = await mountWithRouter(`/${section}/a?tab=activity`)
    await router.push(`/${section}/b?tab=activity`)
    await flushPromises()
    expect(wrapper.find('.detail').text()).toBe('object b')
  })

  it('keeps the page when only the query changes', async () => {
    const { wrapper, router } = await mountWithRouter()
    await router.push('/policies')
    await flushPromises()
    const first = wrapper.find('.list').text()

    await router.push('/policies?page=2')
    await flushPromises()
    expect(wrapper.find('.list').text()).toBe(`${first} 2`)
  })
})

describe('AppLayout page view', () => {
  // A detail page that, like the real ones, reads its id once at setup.
  const DetailPage = defineComponent({
    setup() {
      const id = useRoute().params.id as string
      return () => h('p', { class: 'detail' }, `object ${id}`)
    },
  })
  const ListPage = defineComponent({
    setup() {
      const created = ++listCreated
      return () => h('p', { class: 'list' }, `list ${created} ${String(useRoute().query.page ?? '')}`)
    },
  })
  let listCreated = 0

  async function mountWithRouter() {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().user = { id: 'u1', email: 'jane@example.com', display_name: 'Jane', role: 'admin' } as User
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{
        path: '/',
        component: AppLayout,
        children: [
          { path: 'policies', children: [
            { path: '', name: 'policies', component: ListPage },
            { path: ':id', name: 'policy-detail', component: DetailPage },
          ] },
        ],
      }],
    })
    await router.push('/policies/a')
    await router.isReady()
    const wrapper = mount({ render: () => h(RouterView) }, {
      global: { plugins: [router, i18n, pinia], stubs: { AppSidebar: true, NotificationBell: true } },
    })
    await flushPromises()
    return { wrapper, router }
  }

  it('shows the new object when only the id of the route changes', async () => {
    const { wrapper, router } = await mountWithRouter()
    expect(wrapper.find('.detail').text()).toBe('object a')

    await router.push('/policies/b')
    await flushPromises()
    expect(wrapper.find('.detail').text()).toBe('object b')
  })

  it('keeps the page when only the query changes', async () => {
    const { wrapper, router } = await mountWithRouter()
    await router.push('/policies')
    await flushPromises()
    const first = wrapper.find('.list').text()

    await router.push('/policies?page=2')
    await flushPromises()
    expect(wrapper.find('.list').text()).toBe(`${first} 2`)
  })
})
