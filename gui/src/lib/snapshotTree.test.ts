import { describe, expect, it } from 'vitest'
import type { SnapshotFileEntry } from '@/types'
import {
  baseName,
  commonDir,
  compareNames,
  isBelow,
  isPathSelected,
  nameMatches,
  parentDir,
  pathCrumbs,
  sortEntries,
} from './snapshotTree'

const entry = (path: string, type: 'file' | 'dir' = 'file'): SnapshotFileEntry => ({ path, type, size: 0, mtime: '' })

describe('baseName and parentDir', () => {
  it('splits a path', () => {
    expect(baseName('/home/ana/photos')).toBe('photos')
    expect(baseName('/home/ana/')).toBe('ana')
    expect(baseName('/')).toBe('/')
    expect(parentDir('/home/ana/photos')).toBe('/home/ana')
    expect(parentDir('/home')).toBe('/')
    expect(parentDir('/')).toBe('/')
  })
})

describe('commonDir', () => {
  it('opens at the one backed-up path', () => {
    expect(commonDir(['/home/ana/photos'])).toBe('/home/ana/photos')
  })

  it('opens at the folder that holds every path', () => {
    expect(commonDir(['/srv/www/site', '/srv/www/api', '/srv/www/api/v2'])).toBe('/srv/www')
    expect(commonDir(['/srv/www', '/etc/nginx'])).toBe('/')
  })

  it('compares whole segments, not characters', () => {
    expect(commonDir(['/data/app', '/data/application'])).toBe('/data')
  })

  it('opens at the root without paths', () => {
    expect(commonDir([])).toBe('/')
  })
})

describe('pathCrumbs', () => {
  it('lists every folder from the root', () => {
    expect(pathCrumbs('/home/ana')).toEqual([
      { name: '/', path: '/' },
      { name: 'home', path: '/home' },
      { name: 'ana', path: '/home/ana' },
    ])
    expect(pathCrumbs('/')).toEqual([{ name: '/', path: '/' }])
  })
})

describe('sortEntries', () => {
  it('puts folders first, then sorts naturally', () => {
    const sorted = sortEntries([
      entry('/p/file-10.bin'),
      entry('/p/file-2.bin'),
      entry('/p/zeta', 'dir'),
      entry('/p/File-1.bin'),
      entry('/p/2026', 'dir'),
      entry('/p/2025', 'dir'),
    ])
    expect(sorted.map((e) => baseName(e.path))).toEqual(['2025', '2026', 'zeta', 'File-1.bin', 'file-2.bin', 'file-10.bin'])
  })

  it('keeps a stable order for names that differ only in case', () => {
    expect(compareNames('a', 'A')).not.toBe(0)
    expect(Math.sign(compareNames('a', 'A'))).toBe(-Math.sign(compareNames('A', 'a')))
  })
})

describe('nameMatches', () => {
  it('matches part of the name, ignoring case', () => {
    expect(nameMatches('/p/Report-2026.xlsx', 'report')).toBe(true)
    expect(nameMatches('/report/a.txt', 'report')).toBe(false)
    expect(nameMatches('/p/a.txt', '  ')).toBe(true)
  })
})

describe('selection', () => {
  it('treats everything below a selected folder as selected', () => {
    expect(isPathSelected('/p/a/b.txt', ['/p/a'])).toBe(true)
    expect(isPathSelected('/p/a', ['/p/a'])).toBe(true)
    expect(isPathSelected('/p/ab', ['/p/a'])).toBe(false)
    expect(isBelow('/p/a', '/p/a')).toBe(false)
    expect(isBelow('/p/a', '/')).toBe(true)
  })
})
