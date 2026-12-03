import { describe, expect, it } from 'vitest'
import { h } from 'vue'
import { mount } from '@vue/test-utils'
import { HardDrive } from '@lucide/vue'
import EmptyState from './EmptyState.vue'

describe('EmptyState', () => {
  it('shows the title, the sentence and the next step', () => {
    const wrapper = mount(EmptyState, {
      props: { icon: HardDrive, title: 'No destinations configured', description: 'Create a destination to start storing your backups.' },
      slots: { default: () => h('button', 'New destination') },
    })
    expect(wrapper.text()).toContain('No destinations configured')
    expect(wrapper.text()).toContain('Create a destination to start storing your backups.')
    expect(wrapper.get('button').text()).toBe('New destination')
    // The icon is decoration: the title already says it.
    expect(wrapper.get('svg').attributes('aria-hidden')).toBe('true')
  })

  it('has a smaller form for a section of a page', () => {
    const wrapper = mount(EmptyState, { props: { icon: HardDrive, title: 'No jobs yet', compact: true } })
    expect(wrapper.classes()).toContain('py-10')
    expect(wrapper.findAll('p')).toHaveLength(1)
  })
})
