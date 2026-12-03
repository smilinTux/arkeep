import { beforeEach, describe, expect, it } from 'vitest'
import { MAX_RECENT, readRecent, RECENT_STORAGE_KEY, rememberRecent, useCommandPalette } from './useCommandPalette'

describe('recent entries', () => {
  beforeEach(() => window.localStorage.clear())

  it('puts the latest first without duplicates, up to the maximum', () => {
    for (let i = 0; i < MAX_RECENT + 2; i++) {
      rememberRecent({ id: `agent:${i}`, kind: 'agent', label: `a${i}`, to: `/agents/${i}` })
    }
    rememberRecent({ id: 'agent:3', kind: 'agent', label: 'a3', to: '/agents/3' })
    const ids = readRecent().map((e) => e.id)
    expect(ids[0]).toBe('agent:3')
    expect(ids).toHaveLength(MAX_RECENT)
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('ignores stored data it does not understand', () => {
    window.localStorage.setItem(RECENT_STORAGE_KEY, '{not json')
    expect(readRecent()).toEqual([])
    window.localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify([{ id: 1 }, { id: 'x', kind: 'page', label: 'X', to: '/x' }]))
    expect(readRecent().map((e) => e.id)).toEqual(['x'])
  })
})

describe('useCommandPalette', () => {
  it('opens one dialog at a time', () => {
    const { paletteOpen, shortcutsOpen, openPalette, openShortcuts } = useCommandPalette()
    openPalette()
    expect(paletteOpen.value).toBe(true)
    openShortcuts()
    expect(paletteOpen.value).toBe(false)
    expect(shortcutsOpen.value).toBe(true)
    shortcutsOpen.value = false
  })
})
