import { describe, expect, it } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import JobLogTail from './JobLogTail.vue'
import type { JobLog } from '@/types'

const line = (n: number, level: JobLog['level'] = 'info'): JobLog => ({
    id: `l${n}`, level, message: `line ${n}`, timestamp: '2026-12-03T02:53:04Z',
})

// jsdom does no layout: give the scroller the sizes and the scroll position
// a browser would (scrolling to the end puts scrollTop at scrollHeight minus
// clientHeight, which these tests do not need to model).
function layout(el: HTMLElement, { scrollHeight, clientHeight }: { scrollHeight: number; clientHeight: number }) {
    let top = 0
    Object.defineProperty(el, 'scrollHeight', { configurable: true, get: () => scrollHeight })
    Object.defineProperty(el, 'clientHeight', { configurable: true, get: () => clientHeight })
    Object.defineProperty(el, 'scrollTop', { configurable: true, get: () => top, set: (v: number) => { top = v } })
}

describe('JobLogTail', () => {
    it('lists the lines with their level, errors in the failing colour', async () => {
        const { wrapper } = await mountPage(JobLogTail, { props: { logs: [line(1), line(2, 'error')] } })
        const items = wrapper.findAll('li')
        expect(items).toHaveLength(2)
        expect(items[1]!.text()).toContain('ERROR')
        const message = items[1]!.findAll('span').at(-1)!
        expect(message.text()).toBe('line 2')
        expect(message.classes()).toContain('text-status-failing')
        expect(wrapper.find('[role="log"]').attributes('aria-live')).toBe('off')
        // Nothing to pause on a finished job.
        expect(wrapper.text()).not.toContain('Pause')
    })

    it('says when a finished job logged nothing, and that a live one waits for lines', async () => {
        const done = await mountPage(JobLogTail, { props: { logs: [] } })
        expect(done.wrapper.text()).toContain('No log entries recorded for this job.')
        const live = await mountPage(JobLogTail, { props: { logs: [], live: true } })
        expect(live.wrapper.text()).toContain('Waiting for the first log line.')
        expect(live.wrapper.text()).toContain('Live log')
    })

    it('follows new lines, stops when scrolled up, and jumps back to the latest', async () => {
        const { wrapper } = await mountPage(JobLogTail, { props: { logs: [line(1)], live: true }, attachTo: document.body })
        const log = wrapper.get('[role="log"]').element as HTMLElement
        layout(log, { scrollHeight: 1_000, clientHeight: 200 })

        await wrapper.setProps({ logs: [line(1), line(2)] })
        await flushPromises()
        expect(log.scrollTop).toBe(1_000)
        expect(wrapper.get('[role="log"]').attributes('aria-live')).toBe('polite')

        // The reader scrolls up: following stops, new lines do not move the view.
        log.scrollTop = 100
        await wrapper.get('[role="log"]').trigger('scroll')
        await wrapper.setProps({ logs: [line(1), line(2), line(3)] })
        await flushPromises()
        expect(log.scrollTop).toBe(100)
        expect(wrapper.text()).toContain('Follow')
        const jump = wrapper.findAll('button').find((b) => b.text() === 'Jump to latest')!
        expect(jump.exists()).toBe(true)

        await jump.trigger('click')
        expect(log.scrollTop).toBe(1_000)
        expect(wrapper.text()).toContain('Pause')
        expect(wrapper.text()).not.toContain('Jump to latest')
        wrapper.unmount()
    })

    it('pauses and resumes with the button', async () => {
        const { wrapper } = await mountPage(JobLogTail, { props: { logs: [line(1)], live: true } })
        const button = () => wrapper.findAll('button').find((b) => ['Pause', 'Follow'].includes(b.text()))!
        expect(button().attributes('aria-pressed')).toBe('false')
        await button().trigger('click')
        expect(button().text()).toBe('Follow')
        expect(button().attributes('aria-pressed')).toBe('true')
        expect(wrapper.get('[role="log"]').attributes('aria-live')).toBe('off')
    })
})
