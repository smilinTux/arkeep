import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { mountPage } from '@/test/mount'
import { useCommandPalette } from './useCommandPalette'
import { useAppShortcuts } from './useShortcuts'

const Host = defineComponent({
  setup() {
    useAppShortcuts()
    return () => h('div', [h('input', { 'data-testid': 'field' }), h('button', { 'data-testid': 'button' })])
  },
})

function press(target: EventTarget, key: string, init: KeyboardEventInit = {}) {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init })
  target.dispatchEvent(event)
  return event
}

describe('useAppShortcuts', () => {
  const { paletteOpen, shortcutsOpen } = useCommandPalette()
  afterEach(() => {
    paletteOpen.value = false
    shortcutsOpen.value = false
  })

  it('goes to a page on a "g" sequence', async () => {
    const { router } = await mountPage(Host, { attachTo: document.body })
    expect(press(document.body, 'g').defaultPrevented).toBe(true)
    press(document.body, 'p')
    expect(router.push).toHaveBeenCalledWith('/policies')
  })

  it('opens the palette on Ctrl+K, even from a field, and closes it on a second press', async () => {
    const { wrapper } = await mountPage(Host, { attachTo: document.body })
    const field = wrapper.find('[data-testid="field"]').element
    expect(press(field, 'k', { ctrlKey: true }).defaultPrevented).toBe(true)
    expect(paletteOpen.value).toBe(true)
    press(document.body, 'k', { metaKey: true })
    expect(paletteOpen.value).toBe(false)
  })

  it('opens the shortcuts help on "?" and the palette on "/"', async () => {
    await mountPage(Host, { attachTo: document.body })
    press(document.body, '?', { shiftKey: true })
    expect(shortcutsOpen.value).toBe(true)
    press(document.body, '/')
    expect(paletteOpen.value).toBe(true)
    expect(shortcutsOpen.value).toBe(false)
  })

  it('leaves keys typed into a field alone', async () => {
    const { wrapper, router } = await mountPage(Host, { attachTo: document.body })
    const field = wrapper.find('[data-testid="field"]').element
    press(field, 'g')
    press(field, 'd')
    expect(router.push).not.toHaveBeenCalled()
    expect(press(field, '/').defaultPrevented).toBe(false)
  })

  it('leaves keys alone while another dialog is open', async () => {
    const { router } = await mountPage(Host, { attachTo: document.body })
    const dialog = document.createElement('div')
    dialog.setAttribute('role', 'dialog')
    dialog.setAttribute('data-state', 'open')
    document.body.appendChild(dialog)
    try {
      press(document.body, 'g')
      press(document.body, 'd')
      expect(router.push).not.toHaveBeenCalled()
    } finally {
      dialog.remove()
    }
  })

  it('ignores keys pressed with a modifier', async () => {
    const { router } = await mountPage(Host, { attachTo: document.body })
    press(document.body, 'g', { altKey: true })
    press(document.body, 'd', { altKey: true })
    expect(router.push).not.toHaveBeenCalled()
  })
})
