import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountPage } from '@/test/mount'
import { useCommandPalette } from '@/composables/useCommandPalette'
import { SHORTCUTS } from '@/lib/shortcuts'
import ShortcutsDialog from './ShortcutsDialog.vue'

describe('ShortcutsDialog', () => {
  afterEach(() => { useCommandPalette().shortcutsOpen.value = false })

  it('lists every shortcut with its keys', async () => {
    const { wrapper } = await mountPage(ShortcutsDialog, { attachTo: document.body })
    useCommandPalette().openShortcuts()
    await flushPromises()
    const rows = wrapper.findAll('dt')
    expect(rows).toHaveLength(SHORTCUTS.length)
    const navigation = wrapper.find('[data-testid="shortcuts-navigation"]').text()
    expect(navigation).toContain('Policies')
    expect(navigation).toContain('then')
  })
})
