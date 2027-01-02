import { afterEach, describe, expect, it } from 'vitest'
import { i18n } from '@/i18n'
import type { Job, RestoreTestStatus } from '@/types'
import {
  policyRestoreTestBadge, restoreTestAmount, restoreTestBadge, restoreTestParamsLabel, restoreTestProblems,
} from './restoreTest'

describe('restoreTest', () => {
  afterEach(() => { i18n.global.locale.value = 'en' })

  it.each<[RestoreTestStatus | '', string, string]>([
    ['', 'idle', 'Never tested'],
    ['passed', 'healthy', 'Passed'],
    ['skipped_size', 'warning', 'Partly tested'],
    ['skipped_disk', 'warning', 'Not enough disk space'],
    ['failed', 'failing', 'Failed'],
  ])('shows the result "%s" as %s', (result, status, label) => {
    expect(restoreTestBadge(result)).toEqual({ status, label })
  })

  it.each<[string, RestoreTestStatus | '', boolean, string, string]>([
    ['a failure before being overdue', 'failed', true, 'failing', 'Failed'],
    ['being overdue before the last result', 'skipped_disk', true, 'stale', 'Not tested since Dec 1, 2026'],
    ['overdue after a pass', 'passed', true, 'stale', 'Not tested since Dec 1, 2026'],
    ['the last result when in time', 'skipped_size', false, 'warning', 'Partly tested'],
    ['a policy never tested', '', false, 'idle', 'Never tested'],
  ])('sums up a policy: %s', (_, last, overdue, status, label) => {
    expect(policyRestoreTestBadge({
      last_restore_test_status: last, restore_test_overdue: overdue, last_restore_test_passed_at: '2026-12-01T12:00:00Z',
    })).toEqual({ status, label })
  })

  it('describes the settings a job ran with', () => {
    const job = (type: string, params: unknown) => ({ type, params }) as Pick<Job, 'type' | 'params'>
    expect(restoreTestParamsLabel(job('restore_test', { mode: 'restore_verify', max_bytes: 2 ** 30 })))
      .toBe('Restore and verify, up to 1 GiB per snapshot')
    expect(restoreTestParamsLabel(job('restore_test', { mode: 'restore', max_bytes: 300 * 2 ** 20 })))
      .toBe('Restore, up to 300 MiB per snapshot')
    expect(restoreTestParamsLabel(job('restore_test', null))).toBe('')
    expect(restoreTestParamsLabel(job('check', { mode: 'full' }))).toBe('')
  })

  it('counts files and bytes, in the selected language', () => {
    expect(restoreTestAmount({ files: 1, bytes: 0 })).toBe('1 file, 0 B')
    expect(restoreTestAmount({ files: 12, bytes: 1536 })).toBe('12 files, 1.5 KB')
    i18n.global.locale.value = 'zh-CN'
    expect(restoreTestAmount({ files: 12, bytes: 1536 })).toBe('12 个文件，1.5 KB')
  })

  it('splits the report of a job into one problem per snapshot', () => {
    expect(restoreTestProblems('')).toEqual([])
    expect(restoreTestProblems(
      'snapshot 1a2b3c4d: no file of /srv/a; b fits the limit; command source "app-db" (snapshot 5e6f7a8b): it is empty',
    )).toEqual([
      'snapshot 1a2b3c4d: no file of /srv/a; b fits the limit',
      'command source "app-db" (snapshot 5e6f7a8b): it is empty',
    ])
    expect(restoreTestProblems('agent disconnected')).toEqual(['agent disconnected'])
  })
})
