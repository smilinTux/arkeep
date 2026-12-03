import { afterEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { useFormSections } from './useFormSections'

// body builds a scroll area with three sections whose tops sit at the given
// offsets from the top of the area.
function body(tops: number[]) {
    const el = document.createElement('div')
    el.getBoundingClientRect = () => ({ top: 100 }) as DOMRect
    tops.forEach((top, i) => {
        const s = document.createElement('section')
        s.id = `s${i}`
        s.dataset.formSection = ''
        s.tabIndex = -1
        s.getBoundingClientRect = () => ({ top: 100 + top }) as DOMRect
        el.appendChild(s)
    })
    document.body.appendChild(el)
    return el
}

afterEach(() => { document.body.innerHTML = '' })

describe('useFormSections', () => {
    it('marks the last section whose top has scrolled past the read line', () => {
        const { active, onScroll } = useFormSections(ref(body([-400, 10, 300])))
        onScroll()
        expect(active.value).toBe('s1')
    })

    it('marks the first section before anything has scrolled', () => {
        const { active, onScroll } = useFormSections(ref(body([0, 400, 800])))
        onScroll()
        expect(active.value).toBe('s0')
    })

    it('jumps to a section, keeps it active while scrolling there and can focus it', () => {
        const el = body([0, 400, 800])
        const scroll = vi.fn()
        const target = el.querySelector<HTMLElement>('#s2')!
        target.scrollIntoView = scroll
        const { active, onScroll, jumpTo } = useFormSections(ref(el))

        jumpTo('s2', { focus: true })
        onScroll()

        expect(active.value).toBe('s2')
        expect(scroll).toHaveBeenCalledWith(expect.objectContaining({ block: 'start' }))
        expect(document.activeElement).toBe(target)
    })

    it('ignores a section that is not in the form', () => {
        const { active, jumpTo } = useFormSections(ref(body([0])))
        jumpTo('missing')
        expect(active.value).toBe('')
    })
})
