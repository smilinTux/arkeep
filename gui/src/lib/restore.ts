// Restores: the options a restore can set, the request the restore wizard
// sends, and how a restore preview and a restore job's parameters read. The
// server checks every request again.
import { i18n } from '@/i18n'
import type { OverwriteMode, RestoreAction, RestoreJobParams, RestorePreview } from '@/types'

// OVERWRITE_MODES in the order the wizard offers them. "always" is restic's
// default; restic skips a file whose content is already the same in every mode.
export const OVERWRITE_MODES: OverwriteMode[] = ['always', 'if-changed', 'if-newer', 'never']

// overwriteKey is the i18n key segment of an overwrite mode (vue-i18n keys
// avoid hyphens).
export function overwriteKey(mode: OverwriteMode): 'always' | 'ifChanged' | 'ifNewer' | 'never' {
  return mode === 'if-changed' ? 'ifChanged' : mode === 'if-newer' ? 'ifNewer' : mode
}

// RESTORE_ACTIONS in the order a preview lists them.
export const RESTORE_ACTIONS: RestoreAction[] = ['restored', 'updated', 'unchanged', 'deleted']

// IN_PLACE is the target path that means "the original location".
export const IN_PLACE = '/'

export interface RestoreRequest {
  agentId: string
  targetPath: string
  // includePaths: the selected files and folders, empty for the whole snapshot.
  includePaths: string[]
  overwrite: OverwriteMode
  exactMatch: boolean
  verify: boolean
  // credentials and repoPassword: only for a snapshot whose destination was deleted.
  credentials?: Record<string, string>
  repoPassword?: string
}

// restoreRequestBody is the body of POST /snapshots/{id}/restore and of its
// preview. Options left at restic's default are not sent.
export function restoreRequestBody(r: RestoreRequest): Record<string, unknown> {
  return {
    agent_id: r.agentId,
    target_path: r.targetPath,
    ...(r.includePaths.length > 0 && { include_paths: r.includePaths }),
    ...(r.overwrite !== 'always' && { overwrite: r.overwrite }),
    ...(r.exactMatch && { delete: true }),
    ...(r.verify && { verify: true }),
    ...(r.credentials && { credentials: r.credentials }),
    ...(r.repoPassword && { repo_password: r.repoPassword }),
  }
}

// exactMatchAllowed: in the original location an exact match needs a
// selection, or it would delete everything else on the machine. restic and
// the server refuse it too.
export function exactMatchAllowed(targetPath: string, includePaths: string[]): boolean {
  return targetPath !== IN_PLACE || includePaths.length > 0
}

// previewFiles is the number of files the preview counts for action.
export function previewFiles(p: RestorePreview, action: RestoreAction): number {
  return p.files[action] ?? 0
}

// previewBytes is the size of those files.
export function previewBytes(p: RestorePreview, action: RestoreAction): number {
  return p.bytes[action] ?? 0
}

// previewTotal is the number of files the preview counts, every action included.
export function previewTotal(p: RestorePreview): number {
  return RESTORE_ACTIONS.reduce((n, a) => n + previewFiles(p, a), 0)
}

// isRestoreParams tells a restore job's parameters from a repair's.
export function isRestoreParams(p: object): p is RestoreJobParams {
  return 'target_path' in p
}

// formatRestoreParams lists a restore's parameters on the job page.
export function formatRestoreParams(p: RestoreJobParams): string[] {
  const { t } = i18n.global
  const out = [
    p.target_path === IN_PLACE ? t('restoreParams.inPlace') : t('restoreParams.target', { path: p.target_path }),
    p.paths > 0 ? t('restoreParams.paths', { n: p.paths }, p.paths) : t('restoreParams.whole'),
    t('restoreParams.overwrite', { mode: t(`restoreParams.modes.${overwriteKey(p.overwrite ?? 'always')}`) }),
  ]
  if (p.delete) out.push(t('restoreParams.exactMatch'))
  if (p.verify) out.push(t('restoreParams.verify'))
  return out
}
