import { describe, expect, it } from 'vitest'
import { matchScore, normalize, rankGroups, rankItems, scoreItem } from './commandSearch'

describe('normalize', () => {
  it('lower-cases and drops accents', () => {
    expect(normalize('Café BACKUP')).toBe('cafe backup')
  })
})

describe('matchScore', () => {
  it('ranks whole, prefix, word start, inside and scattered matches in that order', () => {
    const exact = matchScore('db-01', 'db-01')
    const prefix = matchScore('postgres dumps', 'post')
    const wordStart = matchScore('postgres dumps', 'dum')
    const inside = matchScore('postgres dumps', 'gres')
    const scattered = matchScore('postgres dumps', 'pgd')
    expect(exact).toBeGreaterThan(prefix)
    expect(prefix).toBeGreaterThan(wordStart)
    expect(wordStart).toBeGreaterThan(inside)
    expect(inside).toBeGreaterThan(scattered)
    expect(scattered).toBeGreaterThan(0)
  })

  it('finds a word start after an earlier inside match', () => {
    expect(matchScore('xab ab', 'ab')).toBe(60)
  })

  it('does not match single letters out of order or letters that are missing', () => {
    expect(matchScore('web-01', 'z')).toBe(0)
    expect(matchScore('web-01', 'bw')).toBe(0)
  })
})

describe('scoreItem', () => {
  it('needs every word to match the label or a keyword', () => {
    const item = { label: 'Postgres dumps', keywords: ['db-01'] }
    expect(scoreItem(item, 'postgres db')).toBeGreaterThan(0)
    expect(scoreItem(item, 'postgres web')).toBe(0)
  })

  it('weighs the label above a keyword', () => {
    expect(scoreItem({ label: 'db-01' }, 'db')).toBeGreaterThan(scoreItem({ label: 'other', keywords: ['db-01'] }, 'db'))
  })

  it('matches everything on an empty query', () => {
    expect(scoreItem({ label: 'x' }, '  ')).toBeGreaterThan(0)
  })
})

describe('rankItems', () => {
  const items = [
    { label: 'Web server files', keywords: ['web-01'] },
    { label: 'Photo library', keywords: ['nas-01'] },
    { label: 'web-01' },
  ]

  it('puts the best match first and drops non-matches', () => {
    expect(rankItems(items, 'web-01').map((i) => i.label)).toEqual(['web-01', 'Web server files'])
  })

  it('keeps the order and applies the limit on an empty query', () => {
    expect(rankItems(items, '', 2).map((i) => i.label)).toEqual(['Web server files', 'Photo library'])
  })
})

describe('rankGroups', () => {
  const groups = [
    { id: 'pages', items: [{ label: 'Dashboard' }, { label: 'Agents' }] },
    { id: 'agents', items: [{ label: 'nas-01' }, { label: 'agent-x' }] },
  ]

  it('orders groups by their best match and drops empty ones', () => {
    expect(rankGroups(groups, 'nas').map((g) => g.id)).toEqual(['agents'])
    expect(rankGroups(groups, 'agent').map((g) => g.id)).toEqual(['pages', 'agents'])
  })

  it('keeps groups in order without a query, minus empty ones', () => {
    expect(rankGroups([{ id: 'recent', items: [] }, ...groups], '').map((g) => g.id)).toEqual(['pages', 'agents'])
  })

  it('applies each group limit', () => {
    expect(rankGroups([{ id: 'agents', items: groups[1]!.items, limit: 1 }], 'a')[0]!.items).toHaveLength(1)
  })
})
