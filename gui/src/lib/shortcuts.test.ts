import { describe, expect, it } from 'vitest'
import { createSequenceMatcher, isEditableTarget, keyLabel, SHORTCUTS, shortcutForPath } from './shortcuts'

describe('SHORTCUTS', () => {
  it('has no sequence that is the start of another one', () => {
    const keys = SHORTCUTS.map((s) => s.keys.join(' '))
    for (const a of keys) {
      for (const b of keys) {
        if (a !== b) expect(b.startsWith(a + ' ')).toBe(false)
      }
    }
  })

  it('finds the shortcut of a page', () => {
    expect(shortcutForPath('/jobs')?.keys).toEqual(['g', 'j'])
    expect(shortcutForPath('/nowhere')).toBeUndefined()
  })
})

describe('createSequenceMatcher', () => {
  const sequences = [
    { id: 'dashboard', keys: ['g', 'd'] },
    { id: 'help', keys: ['?'] },
  ]

  it('completes a two-key sequence', () => {
    const m = createSequenceMatcher(sequences)
    expect(m.press('g', 0)).toBeNull()
    expect(m.pending).toBe(true)
    expect(m.press('d', 100)).toBe('dashboard')
    expect(m.pending).toBe(false)
  })

  it('completes a one-key sequence at once', () => {
    expect(createSequenceMatcher(sequences).press('?', 0)).toBe('help')
  })

  it('forgets a started sequence after the timeout', () => {
    const m = createSequenceMatcher(sequences, 1000)
    m.press('g', 0)
    expect(m.press('d', 2000)).toBeNull()
  })

  it('lets a key that breaks a sequence start its own', () => {
    const m = createSequenceMatcher(sequences)
    m.press('g', 0)
    expect(m.press('?', 10)).toBe('help')
  })

  it('ignores keys that start nothing', () => {
    const m = createSequenceMatcher(sequences)
    expect(m.press('x', 0)).toBeNull()
    expect(m.pending).toBe(false)
  })
})

describe('isEditableTarget', () => {
  it('is true for text fields and editable elements only', () => {
    const text = document.createElement('input')
    const checkbox = document.createElement('input')
    checkbox.type = 'checkbox'
    const area = document.createElement('textarea')
    const div = document.createElement('div')
    const editable = document.createElement('div')
    editable.contentEditable = 'true'
    // jsdom does not compute isContentEditable from the attribute.
    Object.defineProperty(editable, 'isContentEditable', { value: true })
    expect(isEditableTarget(text)).toBe(true)
    expect(isEditableTarget(area)).toBe(true)
    expect(isEditableTarget(editable)).toBe(true)
    expect(isEditableTarget(checkbox)).toBe(false)
    expect(isEditableTarget(div)).toBe(false)
    expect(isEditableTarget(null)).toBe(false)
  })
})

describe('keyLabel', () => {
  it('prints Mod as Cmd on Apple devices and Ctrl elsewhere', () => {
    expect(keyLabel('Mod', true)).toBe('⌘')
    expect(keyLabel('Mod', false)).toBe('Ctrl')
    expect(keyLabel('k', false)).toBe('K')
  })
})
