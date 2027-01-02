/**
 * Humane errors. The server and restic answer in English and in their own
 * terms ("dial tcp: connection refused", "Fatal: wrong password or no key
 * found"); the GUI shows a short translated summary of what happened and what
 * to try, and keeps the raw text as details for whoever has to dig further.
 * Server strings stay as they are (ADR 0029): only known patterns are
 * translated, everything else shows unchanged.
 */

import { FetchError } from 'ofetch'
import { i18n } from '@/i18n'
import { apiErrorMessage } from '@/services/api'

export const ERROR_KINDS = [
    'offline',
    'unreachable',
    'gateway',
    'forbidden',
    'notFound',
    'rateLimited',
    'agentOffline',
    'wrongPassword',
    'repoDamaged',
    'repoNotFound',
    'locked',
    'connectionRefused',
    'dns',
    'timeout',
    'storageAuth',
    'noSpace',
    'permissionDenied',
    'partialRead',
] as const

export type ErrorKind = (typeof ERROR_KINDS)[number]

export interface HumaneError {
    /** A known kind of error, or null when the message is shown as it is. */
    kind: ErrorKind | null
    /** One line: what happened. */
    summary: string
    /** What to try, for a known kind. */
    hint?: string
    /** The raw text, when the summary replaces it. */
    details?: string
}

// Most specific first: a failed restic run often carries several of these.
const PATTERNS: [RegExp, ErrorKind][] = [
    [/agent is not connected|agent (is )?offline/i, 'agentOffline'],
    [/wrong password|no key found/i, 'wrongPassword'],
    // The password opened the repository, but stored data does not decrypt: damage, not a wrong password.
    [/ciphertext verification failed/i, 'repoDamaged'],
    [/repository does not exist|unable to open config file|is there a repository at the following location/i, 'repoNotFound'],
    [/repository is already locked|unable to create lock|already locked/i, 'locked'],
    [/no space left on device|quota exceeded|insufficient storage/i, 'noSpace'],
    [/access ?denied|signaturedoesnotmatch|invalidaccesskeyid|authentication failed|unable to authenticate|permission denied \(publickey/i, 'storageAuth'],
    [/connection refused/i, 'connectionRefused'],
    [/no such host|server misbehaving|temporary failure in name resolution/i, 'dns'],
    [/i\/o timeout|deadline exceeded|timed out|tls handshake timeout/i, 'timeout'],
    [/permission denied/i, 'permissionDenied'],
    [/at least one source file could not be read|some files could not be read/i, 'partialRead'],
]

function known(kind: ErrorKind, details?: string): HumaneError {
    const { t } = i18n.global
    return {
        kind,
        summary: t(`errorKind.${kind}.summary`),
        hint: t(`errorKind.${kind}.hint`),
        details: details || undefined,
    }
}

/** The kind of a raw server, agent or restic message, if it is a known one. */
export function errorKind(message: string | null | undefined): ErrorKind | null {
    if (!message) return null
    for (const [pattern, kind] of PATTERNS) {
        if (pattern.test(message)) return kind
    }
    return null
}

/**
 * describeMessage explains a raw message stored with a job or a destination
 * (job.error, a destination's last check error): a known one gets a summary
 * and a hint, with the raw text as details; any other one is shown as it is.
 */
export function describeMessage(message: string): HumaneError {
    const kind = errorKind(message)
    return kind ? known(kind, message) : { kind: null, summary: message }
}

/** Whether an API error carries the server's own message ({ error: { message } }). */
function hasServerMessage(err: unknown): boolean {
    const message = (err as { data?: { error?: { message?: unknown } } } | null)?.data?.error?.message
    return typeof message === 'string' && message !== ''
}

/**
 * describeError explains an error thrown by an API call. fallback names what
 * failed ("Could not delete the policy") and is the summary when nothing
 * better is known.
 */
export function describeError(err: unknown, fallback: string): HumaneError {
    const raw = apiErrorMessage(err, fallback)
    const details = raw !== fallback ? raw : undefined
    const status = err instanceof FetchError ? err.status : (err as { status?: number } | null)?.status

    if (typeof navigator !== 'undefined' && navigator.onLine === false) return known('offline', details)
    // No status at all: the request never got an answer.
    if (err instanceof FetchError && !status) return known('unreachable', details)
    // A 502, 503 or 504 without an Arkeep error body came from a proxy that
    // got no answer, which apiErrorMessage already explains. One with a body
    // is the server's own answer (a 503 when restic could not open the
    // repository, for one) and is described like any other message below.
    if ((status === 502 || status === 503 || status === 504) && !hasServerMessage(err)) return known('gateway')
    if (status === 403) return known('forbidden', details)
    if (status === 404) return known('notFound', details)
    if (status === 429) return known('rateLimited', details)

    const kind = errorKind(raw)
    if (kind) return known(kind, raw)
    return { kind: null, summary: raw }
}
