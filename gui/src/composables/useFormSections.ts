import { ref, type Ref } from 'vue'

// How far below the top of the scroll area a section's top may sit and still
// count as the one being read.
const READ_LINE = 32

/**
 * useFormSections tracks which section of a long sheet form is being read and
 * jumps to a section. body is the form's scroll area; its sections are the
 * elements marked data-form-section (FormSection), identified by their id.
 */
export function useFormSections(body: Ref<HTMLElement | null>) {
    const active = ref('')
    // A jump scrolls smoothly past other sections; until it lands, the
    // section asked for stays the active one.
    let jumpingUntil = 0

    function sections(): HTMLElement[] {
        return Array.from(body.value?.querySelectorAll<HTMLElement>('[data-form-section]') ?? [])
    }

    function onScroll() {
        const el = body.value
        if (!el || Date.now() < jumpingUntil) return
        const all = sections()
        if (all.length === 0) return
        const top = el.getBoundingClientRect().top
        let current = all[0]!.id
        for (const s of all) {
            if (s.getBoundingClientRect().top - top <= READ_LINE) current = s.id
        }
        // Scrolled to the end: the last section is in view even when it is
        // too short to reach the top.
        if (el.scrollTop > 0 && el.scrollTop + el.clientHeight >= el.scrollHeight - 2) current = all.at(-1)!.id
        active.value = current
    }

    function jumpTo(id: string, { focus = false } = {}) {
        const target = sections().find((s) => s.id === id)
        if (!target) return
        active.value = id
        jumpingUntil = Date.now() + 700
        const reduce = typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
        target.scrollIntoView?.({ behavior: reduce ? 'auto' : 'smooth', block: 'start' })
        // Moving focus to the section lets a keyboard or screen reader user
        // carry on from where they were sent.
        if (focus) target.focus({ preventScroll: true })
    }

    return { active, onScroll, jumpTo }
}
