// Automatic restore tests (ADR 0033): wording and status of their results.
import { i18n } from '@/i18n'
import { formatBytes } from '@/lib/jobUtils'
import type { Status } from '@/lib/status'
import { splitBytes } from '@/lib/validation'
import type { Job, Policy, RestoreTestMode, RestoreTestStatus } from '@/types'

/** Props for a StatusBadge showing the result of a restore test, '' for none yet. */
export function restoreTestBadge(status: RestoreTestStatus | ''): { status: Status; label: string } {
  const { t } = i18n.global
  switch (status) {
    case '': return { status: 'idle', label: t('restoreTest.never') }
    case 'passed': return { status: 'healthy', label: t('restoreTest.passed') }
    case 'skipped_size': return { status: 'warning', label: t('restoreTest.skippedSize') }
    case 'skipped_disk': return { status: 'warning', label: t('restoreTest.skippedDisk') }
    default: return { status: 'failing', label: t('restoreTest.failed') }
  }
}

/**
 * Props for the one StatusBadge that sums up a policy's restore tests in a
 * list: a failure first, then a test that passed too long ago, then the last
 * result.
 */
export function policyRestoreTestBadge(
  policy: Pick<Policy, 'last_restore_test_status' | 'last_restore_test_passed_at' | 'restore_test_overdue'>,
): { status: Status; label: string } {
  if (policy.restore_test_overdue && policy.last_restore_test_status !== 'failed') {
    return { status: 'stale', label: notTestedSince(policy.last_restore_test_passed_at) }
  }
  return restoreTestBadge(policy.last_restore_test_status)
}

/** "Not tested since Dec 1, 2026", from when a test last passed. */
export function notTestedSince(passedAt: string | null): string {
  const { t, locale } = i18n.global
  return t('restoreTest.notTestedSince', {
    date: passedAt ? new Date(passedAt).toLocaleDateString(locale.value, { dateStyle: 'medium' }) : '',
  })
}

/** "Restore and verify, up to 1 GiB per snapshot", '' for any other job. */
export function restoreTestParamsLabel(job: Pick<Job, 'type' | 'params'>): string {
  if (job.type !== 'restore_test' || !job.params || !('max_bytes' in job.params)) return ''
  const { mode, max_bytes } = job.params
  return `${restoreTestModeLabel(mode)}, ${restoreTestLimitLabel(max_bytes)}`
}

export function restoreTestModeLabel(mode: RestoreTestMode): string {
  const { t } = i18n.global
  switch (mode) {
    case 'restore': return t('restoreTest.modeRestore')
    case 'restore_verify': return t('restoreTest.modeRestoreVerify')
    default: return t('restoreTest.off')
  }
}

/** "up to 1 GiB per snapshot", in the units of the policy form. */
export function restoreTestLimitLabel(maxBytes: number): string {
  const { amount, unit } = splitBytes(maxBytes)
  return i18n.global.t('restoreTest.limit', { size: `${amount} ${unit}` })
}

/** "12 files, 3.4 MB": what a test restored and checked. */
export function restoreTestAmount(result: { files: number; bytes: number }): string {
  return i18n.global.t('restoreTest.amount', result.files, {
    named: { n: result.files, size: formatBytes(result.bytes) },
  })
}

/**
 * The problems a test reported, one per snapshot. The agent joins them with
 * "; ", each starting with the snapshot it is about.
 */
export function restoreTestProblems(error: string): string[] {
  return error ? error.split(/; (?=snapshot [0-9a-f]{8}: |command source ")/) : []
}
