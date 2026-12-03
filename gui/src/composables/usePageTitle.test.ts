import { describe, expect, it } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { mountPage, settle } from '@/test/mount'
import { pageTitleFor, usePageTitle } from './usePageTitle'

describe('usePageTitle', () => {
  it('names the object of the current route until the page unmounts', async () => {
    const name = ref<string | undefined>(undefined)
    const Page = defineComponent({
      setup() {
        usePageTitle(() => name.value)
        return () => h('div')
      },
    })
    const { wrapper } = await mountPage(Page, { path: '/agents/42' })
    expect(pageTitleFor('/agents/42')).toBeUndefined()

    name.value = 'nas-01'
    await settle()
    expect(pageTitleFor('/agents/42')).toBe('nas-01')

    wrapper.unmount()
    expect(pageTitleFor('/agents/42')).toBeUndefined()
  })
})
