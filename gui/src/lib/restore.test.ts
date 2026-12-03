import { describe, expect, it } from 'vitest'
import type { RestorePreview } from '@/types'
import { exactMatchAllowed, formatRestoreParams, isRestoreParams, previewTotal, restoreRequestBody } from './restore'

const base = { agentId: 'a1', targetPath: '/tmp/r', includePaths: [], overwrite: 'always' as const, exactMatch: false, verify: false }

describe('restoreRequestBody', () => {
  it('sends only what differs from restic defaults', () => {
    expect(restoreRequestBody(base)).toEqual({ agent_id: 'a1', target_path: '/tmp/r' })
  })

  it('sends the selection and every option that is set', () => {
    expect(restoreRequestBody({ ...base, includePaths: ['/a'], overwrite: 'if-newer', exactMatch: true, verify: true })).toEqual({
      agent_id: 'a1', target_path: '/tmp/r', include_paths: ['/a'], overwrite: 'if-newer', delete: true, verify: true,
    })
  })

  it('sends the credentials of a deleted destination', () => {
    expect(restoreRequestBody({ ...base, credentials: { access_key: 'AK' }, repoPassword: 'pw' })).toMatchObject({
      credentials: { access_key: 'AK' }, repo_password: 'pw',
    })
  })
})

describe('exactMatchAllowed', () => {
  it('needs a selection in the original location only', () => {
    expect(exactMatchAllowed('/', [])).toBe(false)
    expect(exactMatchAllowed('/', ['/srv/app'])).toBe(true)
    expect(exactMatchAllowed('/tmp/r', [])).toBe(true)
  })
})

describe('previewTotal', () => {
  it('adds every action', () => {
    const p = { files: { restored: 2, unchanged: 5, deleted: 1 }, bytes: {}, items: [], truncated: false, warnings: [] } as unknown as RestorePreview
    expect(previewTotal(p)).toBe(8)
  })
})

describe('formatRestoreParams', () => {
  it('reads a restore job', () => {
    const p = { target_path: '/', paths: 2, overwrite: 'if-changed' as const, delete: true, verify: true }
    expect(isRestoreParams(p)).toBe(true)
    expect(formatRestoreParams(p)).toEqual([
      'Into: the original location',
      'What: 2 selected files or folders',
      'Existing files: overwrite if changed',
      'Extra files: deleted, to match the snapshot exactly',
      'Verified after restoring',
    ])
  })

  it('reads a whole snapshot restore to a folder with defaults', () => {
    expect(formatRestoreParams({ target_path: '/tmp/r', paths: 0 })).toEqual([
      'Into: /tmp/r',
      'What: the whole snapshot',
      'Existing files: always overwrite',
    ])
    expect(isRestoreParams({ action: 'check' })).toBe(false)
  })
})
