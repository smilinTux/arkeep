import { describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { useTabQuery } from './useTabQuery'

const TABS = ['overview', 'retention', 'activity'] as const

async function setup(path: string) {
    const router = createRouter({
        history: createMemoryHistory(),
        routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }],
    })
    await router.push(path)
    await router.isReady()
    let tab!: ReturnType<typeof useTabQuery<(typeof TABS)[number]>>
    const Probe = defineComponent({
        setup() {
            tab = useTabQuery(TABS, 'overview')
            return () => h('span', tab.value)
        },
    })
    const wrapper = mount(Probe, { global: { plugins: [router] } })
    return { router, wrapper, tab: () => tab }
}

describe('useTabQuery', () => {
    it('reads the tab from the URL', async () => {
        const { wrapper } = await setup('/destinations/d1?tab=retention')
        expect(wrapper.text()).toBe('retention')
    })

    it('falls back to the default tab when the URL names none or an unknown one', async () => {
        expect((await setup('/destinations/d1')).wrapper.text()).toBe('overview')
        expect((await setup('/destinations/d1?tab=nope')).wrapper.text()).toBe('overview')
    })

    it('writes the tab to the URL and keeps the other query parameters', async () => {
        const { router, tab } = await setup('/destinations/d1?foo=1')
        tab().value = 'activity'
        await router.isReady()
        await nextTick()
        await new Promise((r) => setTimeout(r))
        expect(router.currentRoute.value.query).toEqual({ foo: '1', tab: 'activity' })
    })

    it('leaves the default tab out of the URL', async () => {
        const { router, tab } = await setup('/destinations/d1?tab=retention')
        tab().value = 'overview'
        await new Promise((r) => setTimeout(r))
        expect(router.currentRoute.value.query).toEqual({})
    })
})
