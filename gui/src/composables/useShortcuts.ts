import { useEventListener } from '@vueuse/core'
import { useRouter } from 'vue-router'
import { useCommandPalette } from '@/composables/useCommandPalette'
import { createSequenceMatcher, isEditableTarget, SHORTCUTS, type ShortcutId } from '@/lib/shortcuts'

/**
 * True while a modal dialog or sheet other than the palette is open: a "g d"
 * typed there must not navigate away from a half-filled form.
 */
function modalOpen(): boolean {
    return document.querySelector('[role="dialog"][data-state="open"]:not([data-command-palette])') !== null
}

/**
 * useAppShortcuts installs the app-wide keyboard shortcuts (lib/shortcuts.ts):
 * Mod+K and "/" open the command palette, "?" the shortcuts help, and "g"
 * sequences go to the main pages. Keys typed into a field, or with Ctrl, Alt
 * or Meta held, are left alone (except Mod+K, which works everywhere).
 */
export function useAppShortcuts(): void {
    const router = useRouter()
    const { paletteOpen, openPalette, openShortcuts } = useCommandPalette()
    const matcher = createSequenceMatcher(SHORTCUTS.filter((s) => s.keys[0] !== 'Mod'))

    function run(id: ShortcutId): void {
        const def = SHORTCUTS.find((s) => s.id === id)
        if (def?.to) {
            router.push(def.to)
            return
        }
        if (id === 'help') openShortcuts()
        else openPalette()
    }

    useEventListener(document, 'keydown', (event: KeyboardEvent) => {
        if (event.defaultPrevented || event.isComposing) return
        const mod = event.metaKey || event.ctrlKey
        if (mod && !event.altKey && !event.shiftKey && event.key.toLowerCase() === 'k') {
            event.preventDefault()
            if (paletteOpen.value) paletteOpen.value = false
            else run('palette')
            return
        }
        if (mod || event.altKey || event.key.length !== 1) return
        if (isEditableTarget(event.target) || paletteOpen.value || modalOpen()) {
            matcher.reset()
            return
        }
        const id = matcher.press(event.key)
        if (matcher.pending) {
            // Swallow the "g" so it does not scroll or type anywhere.
            event.preventDefault()
            return
        }
        if (id) {
            event.preventDefault()
            run(id)
        }
    })
}
