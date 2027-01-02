import { afterEach, describe, expect, it, vi } from 'vitest'
import { FetchError } from 'ofetch'
import { describeError, describeMessage, errorKind } from './errors'

function fetchError(status?: number, message?: string): FetchError {
  const e = new FetchError('request failed')
  if (status) Object.assign(e, { status, statusCode: status })
  if (message) Object.assign(e, { data: { error: { message } } })
  return e
}

describe('errorKind', () => {
  it.each([
    ['agent is not connected - ensure the agent is online and try again', 'agentOffline'],
    ['Fatal: wrong password or no key found', 'wrongPassword'],
    ['decrypting blob <data/7c33ffc5> from pack 49413c31 failed: ciphertext verification failed', 'repoDamaged'],
    ['config or key 1f2e is damaged: ciphertext verification failed', 'repoDamaged'],
    ['Fatal: unable to open config file: Stat: stat /srv/repo/config: no such file or directory\nIs there a repository at the following location?', 'repoNotFound'],
    ['unable to create lock in backend: repository is already locked by PID 1234', 'locked'],
    ['dial tcp 10.0.0.9:22: connect: connection refused', 'connectionRefused'],
    ['dial tcp: lookup s3.example.com on 127.0.0.53:53: no such host', 'dns'],
    ['Get "https://s3.example.com/": dial tcp: i/o timeout', 'timeout'],
    ['client.BucketExists: Access Denied.', 'storageAuth'],
    ['ssh: handshake failed: Permission denied (publickey)', 'storageAuth'],
    ['write /srv/repo/data/ab/abc: no space left on device', 'noSpace'],
    ['open /etc/shadow: permission denied', 'permissionDenied'],
    ['Warning: at least one source file could not be read', 'partialRead'],
  ])('reads %j as %s', (message, kind) => {
    expect(errorKind(message)).toBe(kind)
  })

  it('knows nothing of other messages', () => {
    expect(errorKind('name already in use')).toBeNull()
    expect(errorKind('')).toBeNull()
  })
})

describe('describeMessage', () => {
  it('summarises a known message and keeps the raw text as details', () => {
    const raw = 'Fatal: wrong password or no key found'
    expect(describeMessage(raw)).toEqual({
      kind: 'wrongPassword',
      summary: 'The repository password is wrong.',
      hint: 'Check the password saved with the destination.',
      details: raw,
    })
  })

  it('shows any other message as it is', () => {
    expect(describeMessage('policy has no destinations')).toEqual({ kind: null, summary: 'policy has no destinations' })
  })
})

describe('describeError', () => {
  afterEach(() => vi.restoreAllMocks())

  it('explains a known server message', () => {
    const humane = describeError(fetchError(409, 'agent is not connected - ensure the agent is online and try again'), 'Could not run')
    expect(humane.kind).toBe('agentOffline')
    expect(humane.summary).toBe('The agent is offline.')
    expect(humane.details).toContain('agent is not connected')
  })

  it('keeps a server message it does not know', () => {
    expect(describeError(fetchError(400, 'name already in use'), 'Could not save')).toEqual({ kind: null, summary: 'name already in use' })
  })

  it('falls back to what failed without a message', () => {
    expect(describeError(new Error(''), 'Could not save')).toEqual({ kind: null, summary: 'Could not save' })
  })

  it.each([
    [403, 'forbidden'],
    [404, 'notFound'],
    [429, 'rateLimited'],
    [502, 'gateway'],
    [504, 'gateway'],
  ])('reads HTTP %i as %s', (status, kind) => {
    expect(describeError(fetchError(status), 'Could not save').kind).toBe(kind)
  })

  it.each([502, 503, 504])('prefers the server message of an HTTP %i', (status) => {
    const message = 'repository does not exist: unable to open config file: stat /srv/repo/config: no such file or directory'
    const got = describeError(fetchError(status, message), 'Could not sync')
    expect(got.kind).toBe('repoNotFound')
    expect(got.details).toBe(message)
  })

  it('shows an unknown server message of an HTTP 503 as it is', () => {
    expect(describeError(fetchError(503, 'snapshot sync is busy'), 'Could not sync')).toEqual({ kind: null, summary: 'snapshot sync is busy' })
  })

  it('tells an unanswered request from a refused one', () => {
    expect(describeError(fetchError(), 'Could not save').kind).toBe('unreachable')
  })

  it('says so when the browser is offline', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    expect(describeError(fetchError(), 'Could not save').kind).toBe('offline')
  })
})
